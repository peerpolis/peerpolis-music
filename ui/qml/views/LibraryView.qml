import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: libraryView

    property string activeTab: "all" // "all", "liked", "playlists", "albums", "artists"
    readonly property int allPreviewLimit: 8
    property var sectionCollapsed: ({ liked: false, playlists: false, albums: false, artists: false })
    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})
    property var localTrackStates: ({})
    // UI Milestone 27: pin-kind badges/filter. `pinnedTrackKinds` may be supplied by the
    // shell; `offlinePinKinds` is refreshed from offline.list pins (which now carry pin_kind).
    property var pinnedTrackKinds: ({})
    property var offlinePinKinds: ({})
    property var offlinePinProvenances: ({})
    property var mirrorStatus: null
    property var pinnedScopes: ({})
    property var pinnedScopeTracks: ({})
    property var offlineScopes: ({})
    property var offlineStarting: ({})
    property var offlineStats: null
    property bool offlineOnlyFilter: false
    property string pinKindFilter: "all" // "all" | "deliberate" | "auto_cache" | "prefetch"
    property string likedFilter: ""
    property string selectedPlaylistId: ""
    property string selectedPlaylistName: ""
    property string selectedPlaylistDesc: ""
    property string statusMessage: ""
    property bool statusIsError: false
    property string exportPreviewTitle: ""
    property string exportPreviewContent: ""

    // Tier 0 Self-Group Sync state
    property var syncStatus: null
    property bool syncRunning: false

    // Share Playlist to Group / Channel dialog state
    property var shareTargetGroups: []
    property var shareTargetChannels: []
    property string shareTargetType: "group" // "group" or "channel"
    property string shareTargetId: ""
    property string shareVisibility: "ISOLATED"
    property bool shareProactiveSeed: false
    property string shareReleaseNotes: ""

    property string reqLikedId: ""
    property string reqPlaylistsId: ""
    property string reqPlaylistTracksId: ""
    property string reqAlbumsId: ""
    property string reqArtistsId: ""
    property string reqExportId: ""
    property string reqImportId: ""
    property bool importCommitting: false
    property string reqYouTubePlaylistCapabilityId: ""
    property bool youtubePlaylistImportSupported: false
    property string youtubePlaylistImportMessage: qsTr("Checking YouTube Music playlist import support…")
    property string reqSyncStatusId: ""
    property string reqSyncRunId: ""
    property string reqShareGroupsId: ""
    property string reqShareChannelsId: ""
    property string reqSharePlaylistId: ""
    property string reqOfflinePinsId: ""
    property string reqMirrorStatusId: ""
    // UI Milestone 75: derived offline inventory (library.offline.*).
    property var offlineInventory: []
    property var offlineDevices: []
    property var offlineSummary: null
    property var offlineFreshness: null
    property bool offlineLoading: false
    property string offlineError: ""
    property string reqOfflineSummaryId: ""
    property string reqOfflineInventoryId: ""
    property string offlineSelectedDevice: "self"
    // UI Milestone 65: playlist folders and smart-playlist editing.
    property var folderRows: []
    property var expandedFolderIds: ({})
    property string reqFoldersId: ""
    property string reqSmartRulesId: ""
    property string reqFolderMutationId: ""
    property string selectedPlaylistKind: ""

    readonly property var selectedShareTarget: {
        var list = shareTargetType === "channel" ? shareTargetChannels : shareTargetGroups
        for (var i = 0; i < list.length; ++i) {
            var id = shareTargetType === "channel" ? list[i].channel_id : list[i].group_id
            if (id === shareTargetId) return list[i]
        }
        return list.length > 0 ? list[0] : null
    }

    readonly property bool shareTargetLockedIsolated: {
        var tgt = selectedShareTarget
        if (!tgt) return true
        if (tgt.visibility_locked_isolated !== undefined) return !!tgt.visibility_locked_isolated
        return tgt.tier === "GROUP_TIER_SELF" || (!tgt.allow_public_swarm_bridge && tgt.tier !== "GROUP_TIER_PUBLIC")
    }

    readonly property var shareTargetAllowedVisibilities: {
        var tgt = selectedShareTarget
        if (!tgt) return ["ISOLATED"]
        if (tgt.allowed_visibilities && tgt.allowed_visibilities.length > 0) return tgt.allowed_visibilities
        return shareTargetLockedIsolated ? ["ISOLATED"] : ["ISOLATED", "HYBRID_RECIPROCAL"]
    }

    readonly property string shareTargetLockReason: {
        var tgt = selectedShareTarget
        if (!tgt) return qsTr("Select a destination group or channel.")
        if (tgt.visibility_lock_reason && tgt.visibility_lock_reason.length > 0) return tgt.visibility_lock_reason
        if (shareTargetLockedIsolated) return qsTr("Locked to ISOLATED by group visibility contract.")
        return ""
    }

    signal openArtist(string mbid, var hint)
    signal cancelOfflineRequested(string scopeType, string scopeId)
    signal openAlbum(string mbid, var hint)
    signal playTrack(var track)
    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)
    signal startRadioFromTrack(var track)
    signal openMigrationWizardRequested()
    signal inspectTrackFilesRequested(var track)
    signal openDownloadSettingsRequested()

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    contentWidth: availableWidth
    clip: true

    JsonListModel { id: likedSongsModel }
    JsonListModel { id: playlistsModel }
    JsonListModel { id: playlistTracksModel }
    JsonListModel { id: foldersModel }
    JsonListModel { id: folderRowsModel; objectName: "folderRowsModel" }
    JsonListModel { id: savedAlbumsModel }
    JsonListModel { id: followedArtistsModel }

    function refreshSyncStatus() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqSyncStatusId = coreBridge.callAsyncParams("library.sync.status", {})
    }

    function runTier0Sync() {
        if (!hasBridge || !coreBridge.coreConnected || syncRunning) return
        syncRunning = true
        statusMessage = qsTr("Syncing library manifests with Tier 0 Self-Group...")
        statusIsError = false
        reqSyncRunId = coreBridge.callAsyncParams("library.sync.run", { force: true })
    }

    function openSharePlaylistDialog() {
        if (!hasBridge || !coreBridge.coreConnected || selectedPlaylistId.length === 0) return
        shareTargetType = "group"
        shareTargetId = ""
        shareVisibility = "ISOLATED"
        shareProactiveSeed = false
        shareReleaseNotes = ""
        reqShareGroupsId = coreBridge.callAsyncParams("groups.list", {})
        reqShareChannelsId = coreBridge.callAsyncParams("channels.list", {})
        sharePlaylistDialog.open()
    }

    function refreshAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqLikedId = coreBridge.callAsyncParams("library.liked.list", { query: likedFilter, limit: 200 })
        reqPlaylistsId = coreBridge.callAsyncParams("library.playlists.list", {})
        reqFoldersId = coreBridge.callAsyncParams("library.folders.list", {})
        reqAlbumsId = coreBridge.callAsyncParams("library.savedAlbums.list", {})
        reqArtistsId = coreBridge.callAsyncParams("library.followedArtists.list", {})
        reqSyncStatusId = coreBridge.callAsyncParams("library.sync.status", {})
        reqOfflinePinsId = coreBridge.callAsyncParams("offline.list", {})
        reqMirrorStatusId = coreBridge.callAsyncParams("library.mirror.status", {})
        reqOfflineSummaryId = coreBridge.callAsyncParams("library.offline.summary", {})
        if (activeTab === "offline") loadOfflineInventory()
        refreshYouTubePlaylistCapability()
        if (selectedPlaylistId.length > 0) {
            loadPlaylistTracks(selectedPlaylistId)
        }
    }

    // UI Milestone 75: the inventory is a Go projection; QML only pages it.
    function loadOfflineInventory() {
        if (!hasBridge || !coreBridge.coreConnected) return
        offlineLoading = true
        offlineError = ""
        reqOfflineInventoryId = coreBridge.callAsyncParams("library.offline.inventory", {
            device: offlineSelectedDevice,
            limit: 100
        })
    }

    function applyOfflineSummary(data) {
        if (!data) return
        offlineSummary = data.summary ? data.summary : null
        offlineDevices = data.devices ? data.devices : []
        offlineFreshness = data.freshness ? data.freshness : null
    }

    function applyOfflineInventory(data) {
        if (!data) return
        var items = data.items ? data.items : []
        // A device section is only shown when it can be verified; the core
        // already omits unverifiable rows, so this is a straight projection.
        var merged = []
        for (var i = 0; i < items.length; ++i) merged.push(items[i])
        offlineInventory = merged
        offlineDevices = data.devices ? data.devices : offlineDevices
        offlineFreshness = data.freshness ? data.freshness : offlineFreshness
        if (data.summary) offlineSummary = data.summary
    }

    function playlistRowFor(playlist, depth) {
        return {
            kind: "playlist",
            id: String(playlist.id),
            name: String(playlist.name || ""),
            depth: depth,
            smart: String(playlist.kind || "static") === "smart",
            trackCount: Number(playlist.track_count || 0),
            raw: playlist
        }
    }

    function rebuildFolderRows() {
        var folders = []
        for (var i = 0; i < foldersModel.count; ++i) folders.push(foldersModel.get(i))
        var playlists = []
        for (var j = 0; j < playlistsModel.count; ++j) playlists.push(playlistsModel.get(j))

        var byParent = {}
        for (var f = 0; f < folders.length; ++f) {
            var parent = folders[f].parent_id ? String(folders[f].parent_id) : ""
            if (!byParent[parent]) byParent[parent] = []
            byParent[parent].push(folders[f])
        }
        var rows = []
        function appendPlaylists(folderId, depth) {
            for (var p = 0; p < playlists.length; ++p) {
                var folder = playlists[p].folder_id ? String(playlists[p].folder_id) : ""
                if (folder === folderId) rows.push(libraryView.playlistRowFor(playlists[p], depth))
            }
        }
        function walk(folderId, depth) {
            var kids = byParent[folderId] || []
            kids.sort(function(a, b) {
                var delta = Number(a.position || 0) - Number(b.position || 0)
                if (delta !== 0) return delta
                return String(a.name || "").localeCompare(String(b.name || ""))
            })
            for (var k = 0; k < kids.length; ++k) {
                var folder = kids[k]
                var expanded = libraryView.expandedFolderIds[String(folder.id)] === true
                var count = 0
                for (var c = 0; c < playlists.length; ++c) {
                    if (String(playlists[c].folder_id || "") === String(folder.id)) count++
                }
                rows.push({
                    kind: "folder",
                    id: String(folder.id),
                    name: String(folder.name || ""),
                    depth: depth,
                    expanded: expanded,
                    count: count
                })
                if (expanded) {
                    walk(String(folder.id), depth + 1)
                    appendPlaylists(String(folder.id), depth + 1)
                }
            }

        }
        walk("", 0)
        appendPlaylists("", 0)
        folderRows = rows
        folderRowsModel.setItems(rows)
    }

    function toggleFolder(folderId) {
        var next = Object.assign({}, expandedFolderIds)
        next[String(folderId)] = next[String(folderId)] !== true
        expandedFolderIds = next
        rebuildFolderRows()
    }

    function folderOptions() {
        var out = [{ id: "", name: qsTr("Top level") }]
        for (var i = 0; i < foldersModel.count; ++i) {
            var f = foldersModel.get(i)
            out.push({ id: String(f.id), name: String(f.name) })
        }
        return out
    }

    function playlistById(playlistId) {
        for (var i = 0; i < playlistsModel.count; ++i) {
            var item = playlistsModel.get(i)
            if (String(item.id) === String(playlistId)) return item
        }
        return null
    }

    function openCreatePlaylist(smartMode) {
        playlistDialog.folders = folderOptions()
        playlistDialog.openCreate(smartMode === true)
    }

    function openEditPlaylist(playlistId) {
        var playlist = playlistById(playlistId)
        if (!playlist) return
        if (String(playlist.kind || "static") === "smart") {
            reqSmartRulesId = coreBridge.callAsyncParams("library.playlists.smart.get", { playlist_id: playlistId })
            return
        }
        playlistDialog.folders = folderOptions()
        playlistDialog.openEdit(playlist, null)
    }

    function openSmartPlaylistEditor() {
        if (selectedPlaylistId.length === 0) return
        openEditPlaylist(selectedPlaylistId)
    }

    function movePlaylistToFolder(playlistId, folderId) {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqFolderMutationId = coreBridge.callAsyncParams("library.playlists.move", {
            playlist_id: playlistId,
            folder_id: folderId
        })
    }

    function materializeSelectedSmartPlaylist() {
        if (!hasBridge || !coreBridge.coreConnected || selectedPlaylistId.length === 0) return
        var name = qsTr("%1 (copy)").arg(selectedPlaylistName.length > 0 ? selectedPlaylistName : qsTr("Smart playlist"))
        reqFolderMutationId = coreBridge.callAsyncParams("library.playlists.smart.materialize", {
            playlist_id: selectedPlaylistId,
            name: name
        })
    }

    function isSectionCollapsed(key) {
        return activeTab === "all" && !!sectionCollapsed[key]
    }

    function toggleSectionCollapsed(key) {
        var next = Object.assign({}, sectionCollapsed)
        next[key] = !next[key]
        sectionCollapsed = next
    }

    function visibleTrackCount(modelObj) {
        if (!modelObj) return 0
        var n = 0
        for (var i = 0; i < modelObj.count; ++i) {
            if (rowVisible(modelObj.get(i))) ++n
        }
        return n
    }

    function visibleAlbumCount() {
        if (!savedAlbumsModel) return 0
        var n = 0
        for (var i = 0; i < savedAlbumsModel.count; ++i) {
            var it = savedAlbumsModel.get(i)
            var id = it && it.release_group_mbid ? String(it.release_group_mbid) : (it && it.album_key ? String(it.album_key) : "")
            if (!offlineOnlyFilter || hasScopeTracks("album", id)) ++n
        }
        return n
    }

    function focusActiveList() {
        if (activeTab === "all") {
            if (!isSectionCollapsed("liked") && libraryLikedList.focusFirst()) return true
            if (!isSectionCollapsed("playlists") && libraryPlaylistList.focusFirst()) return true
            return false
        }
        if (activeTab === "liked") return libraryLikedList.focusFirst()
        if (activeTab === "playlists") return libraryPlaylistList.focusFirst()
        return false
    }

    onActiveTabChanged: {
        libraryLikedList.reset()
        libraryPlaylistList.reset()
    }

    onOfflineOnlyFilterChanged: {
        libraryLikedList.reset()
        libraryPlaylistList.reset()
    }

    onPinKindFilterChanged: {
        libraryLikedList.reset()
        libraryPlaylistList.reset()
    }

    function playlistImportOptions() {
        var out = []
        for (var i = 0; i < playlistsModel.count; ++i) {
            var item = playlistsModel.get(i)
            if (item && item.id) out.push({ id: String(item.id), name: item.name ? String(item.name) : "" })
        }
        return out
    }

    function openImportDialog(playlistId) {
        if (!libraryView.hasBridge || !coreBridge.coreConnected) return
        playlistImportDialog.playlists = libraryView.playlistImportOptions()
        playlistImportDialog.defaultPlaylistId = playlistId && String(playlistId).length > 0 ? String(playlistId) : libraryView.selectedPlaylistId
        playlistImportDialog.openWith(playlistId, "file")
    }

    function refreshYouTubePlaylistCapability() {
        if (!libraryView.hasBridge || !coreBridge.coreConnected) return
        if (libraryView.reqYouTubePlaylistCapabilityId.length > 0) return
        libraryView.reqYouTubePlaylistCapabilityId = coreBridge.callAsyncParams("youtube.playlist.capability", {})
    }

    function openYouTubeImportDialog(playlistId) {
        if (!libraryView.hasBridge || !coreBridge.coreConnected) return
        if (!libraryView.youtubePlaylistImportSupported) {
            libraryView.statusMessage = libraryView.youtubePlaylistImportMessage
            libraryView.statusIsError = true
            return
        }
        playlistImportDialog.playlists = libraryView.playlistImportOptions()
        playlistImportDialog.defaultPlaylistId = playlistId && String(playlistId).length > 0 ? String(playlistId) : libraryView.selectedPlaylistId
        playlistImportDialog.openWith(playlistId, "youtube")
    }

    function importTargetParams() {
        var params = {}
        var targetId = playlistImportDialog.targetPlaylistId
        var targetName = playlistImportDialog.targetPlaylistName
        if (targetId.length > 0) {
            params.playlist_id = targetId
        } else if (targetName.length > 0) {
            params.name = targetName
        }
        return params
    }

    function requestImportPreview(localPath) {
        if (!libraryView.hasBridge || !coreBridge.coreConnected) return
        var params = libraryView.importTargetParams()
        params.local_path = localPath
        params.format = "auto"
        params.dry_run = true
        libraryView.importCommitting = false
        libraryView.reqImportId = coreBridge.callAsyncParams("library.playlists.import", params)
    }

    function requestImportCommit() {
        if (!libraryView.hasBridge || !coreBridge.coreConnected) return
        var params
        if (playlistImportDialog.youtubeMode) {
            params = libraryView.youtubeImportTargetParams()
            params.playlist_id = playlistImportDialog.youtubeResolvedSource
            params.dry_run = false
        } else {
            params = libraryView.importTargetParams()
            params.local_path = playlistImportDialog.selectedPath
            params.format = "auto"
            params.dry_run = false
        }
        libraryView.importCommitting = true
        libraryView.reqImportId = coreBridge.callAsyncParams(
            playlistImportDialog.youtubeMode ? "youtube.playlist.import" : "library.playlists.import", params)
    }

    function youtubeImportTargetParams() {
        var params = {}
        var targetId = playlistImportDialog.targetPlaylistId
        var targetName = playlistImportDialog.targetPlaylistName
        if (targetId.length > 0) {
            params.target_playlist_id = targetId
        } else if (targetName.length > 0) {
            params.name = targetName
        }
        return params
    }

    function requestYouTubePreview(source, cursor, limit) {
        if (!libraryView.hasBridge || !coreBridge.coreConnected) return
        libraryView.reqImportId = coreBridge.callAsyncParams("youtube.playlist.resolve", {
            playlist_id: source,
            cursor: cursor || "",
            limit: limit
        })
    }

    function loadPlaylistTracks(playlistId) {
        selectedPlaylistId = playlistId
        libraryPlaylistList.reset()
        if (!hasBridge || !coreBridge.coreConnected || playlistId.length === 0) {
            playlistTracksModel.clear()
            return
        }
        reqPlaylistTracksId = coreBridge.callAsyncParams("library.playlists.tracks", { playlist_id: playlistId })
    }

    function modelToTrackList(modelObj) {
        var list = []
        for (var i = 0; i < modelObj.count; ++i) {
            list.push(modelObj.get(i))
        }
        return list
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = item.track_key ? item.track_key : (item.recording_mbid ? item.recording_mbid : "")
        if (key.length > 0 && likedKeys[key] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return likedKeys["track:" + a + "|" + t] === true
    }

    function canonicalTrackKey(item) {
        if (!item) return ""
        if (item.track_key && item.track_key.length > 0) return item.track_key
        if (item.recording_mbid && item.recording_mbid.length > 0) return item.recording_mbid
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return "track:" + a + "|" + t
    }

    function isTrackPinned(item) {
        if (!item || !pinnedTrackKeys) return false
        var key = canonicalTrackKey(item)
        if (key.length > 0 && pinnedTrackKeys[key] === true) return true
        if (item.recording_mbid && pinnedTrackKeys[item.recording_mbid] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return pinnedTrackKeys["track:" + a + "|" + t] === true
    }

    // UI Milestone 29: canonical-key lookup of the Go-projected device-local state.
    function localStateFor(item) {
        if (!item || !localTrackStates) return ""
        var key = canonicalTrackKey(item)
        if (key.length > 0 && localTrackStates[key]) return localTrackStates[key]
        if (item.recording_mbid && localTrackStates[item.recording_mbid]) return localTrackStates[item.recording_mbid]
        var a = item.artist_name ? String(item.artist_name).toLowerCase().trim() : ""
        var t = item.title ? String(item.title).toLowerCase().trim() : ""
        var fallback = "track:" + a + "|" + t
        return localTrackStates[fallback] ? localTrackStates[fallback] : ""
    }

    function pinKindOf(item) {
        if (!item) return ""
        var key = canonicalTrackKey(item)
        if (key.length > 0 && offlinePinKinds && typeof offlinePinKinds[key] === "string") {
            return offlinePinKinds[key]
        }
        if (item.recording_mbid && offlinePinKinds
                && typeof offlinePinKinds[String(item.recording_mbid)] === "string") {
            return offlinePinKinds[String(item.recording_mbid)]
        }
        if (item.pin_kind) return String(item.pin_kind)
        if (key.length > 0 && pinnedTrackKinds && typeof pinnedTrackKinds[key] === "string") {
            return pinnedTrackKinds[key]
        }
        if (item.recording_mbid && pinnedTrackKinds
                && typeof pinnedTrackKinds[String(item.recording_mbid)] === "string") {
            return pinnedTrackKinds[String(item.recording_mbid)]
        }
        return ""
    }

    function pinKindLabel(kind) {
        switch (String(kind || "")) {
        case "deliberate": return qsTr("Downloaded")
        case "auto_cache": return qsTr("Auto-cache")
        case "prefetch": return qsTr("Prefetch")
        default: return ""
        }
    }

    function rowVisible(item) {
        if (offlineOnlyFilter && !isTrackPinned(item)) return false
        if (pinKindFilter !== "all" && pinKindOf(item) !== pinKindFilter) return false
        return true
    }

    // offline.list pins now carry pin_kind; build a key -> kind projection for the
    // badges without parsing JSON in QML (the daemon payload is already structured).
    function applyOfflinePinKinds(data) {
        var kinds = {}
        var pins = data && data.pins ? data.pins : []
        for (var i = 0; i < pins.length; ++i) {
            var p = pins[i]
            if (!p || String(p.status || "") !== "pinned") continue
            var kind = p.pin_kind ? String(p.pin_kind) : ""
            if (kind.length === 0) continue
            var key = p.track_key ? String(p.track_key) : ""
            if (key.length === 0 && p.recording_mbid) key = String(p.recording_mbid)
            if (key.length > 0) kinds[key] = kind
            if (p.recording_mbid) kinds[String(p.recording_mbid)] = kind
        }
        offlinePinKinds = kinds
    }

    function applyOfflinePinProvenances(data) {
        var provs = {}
        var pins = data && data.pins ? data.pins : []
        for (var i = 0; i < pins.length; ++i) {
            var p = pins[i]
            if (!p || String(p.status || "") !== "pinned") continue
            var prov = p.storage_provenance ? String(p.storage_provenance) : ""
            if (prov.length === 0) continue
            var key = p.track_key ? String(p.track_key) : ""
            if (key.length === 0 && p.recording_mbid) key = String(p.recording_mbid)
            if (key.length > 0) provs[key] = prov
            if (p.recording_mbid) provs[String(p.recording_mbid)] = prov
        }
        offlinePinProvenances = provs
    }

    function pinProvenanceOf(item) {
        if (!item) return ""
        var key = canonicalTrackKey(item)
        if (key.length > 0 && offlinePinProvenances && typeof offlinePinProvenances[key] === "string") {
            return offlinePinProvenances[key]
        }
        if (item.recording_mbid && offlinePinProvenances
                && typeof offlinePinProvenances[String(item.recording_mbid)] === "string") {
            return offlinePinProvenances[String(item.recording_mbid)]
        }
        if (item.storage_provenance) return String(item.storage_provenance)
        return ""
    }

    function pinProvenanceLabel(prov) {
        switch (String(prov || "")) {
        case "mirror": return qsTr("Mirrored locally")
        case "daemon_library": return qsTr("Daemon library")
        case "legacy_offline": return qsTr("Legacy folder")
        default: return ""
        }
    }

    function pinProvenanceHint(prov) {
        switch (String(prov || "")) {
        case "mirror": return qsTr("Saved in the local remote-daemon library mirror on this device.")
        case "daemon_library": return qsTr("Stored in the co-located peerpolisd content library.")
        case "legacy_offline": return qsTr("Stored in the deprecated per-device offline folder.")
        default: return ""
        }
    }

    function isScopePinned(scopeType, scopeId) {
        if (!pinnedScopes) return false
        return pinnedScopes[scopeType + ":" + scopeId] === true
    }

    function scopeProgress(scopeType, scopeId) {
        var key = scopeType + ":" + scopeId
        var start = offlineStarting[key]
        var snap = offlineScopes[key]
        if (start !== undefined && (snap === undefined
                || Number(snap.updated_at_ms || 0) <= Number(start.started_at_ms || 0))) {
            return start
        }
        if (snap !== undefined) return snap
        return null
    }

    function scopeActive(scopeType, scopeId) {
        var p = scopeProgress(scopeType, scopeId)
        return !!p && (p.scope_state === "starting" || p.scope_state === "resolving"
            || p.scope_state === "downloading")
    }

    function hasScopeTracks(scopeType, scopeId) {
        if (!pinnedScopeTracks) return false
        var keys = pinnedScopeTracks[scopeType + ":" + scopeId]
        return !!keys && keys.length > 0
    }

    function scopeTracksComplete(scopeType, scopeId, model) {
        if (!model || model.count === 0 || !pinnedScopeTracks) return false
        var keys = pinnedScopeTracks[scopeType + ":" + scopeId] || []
        for (var i = 0; i < model.count; ++i) {
            var item = model.get(i)
            var tk = item.track_key ? String(item.track_key)
                : (item.recording_mbid ? String(item.recording_mbid) : "")
            if (tk.length > 0 && keys.indexOf(tk) < 0) return false
        }
        return true
    }

    function formatBytes(bytes) {
        var b = Number(bytes || 0)
        if (b <= 0) return "0 MB"
        if (b < 1024 * 1024) return Math.max(1, Math.round(b / 1024)) + " KB"
        if (b < 1024 * 1024 * 1024) return (b / (1024 * 1024)).toFixed(1) + " MB"
        return (b / (1024 * 1024 * 1024)).toFixed(2) + " GB"
    }

    Component.onCompleted: refreshAll()

    Connections {
        target: hasBridge ? coreBridge : null

        function onCoreConnectedChanged() {
            if (coreBridge.coreConnected) {
                libraryView.refreshAll()
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === libraryView.reqYouTubePlaylistCapabilityId && method === "youtube.playlist.capability") {
                libraryView.reqYouTubePlaylistCapabilityId = ""
                if (ok && data) {
                    libraryView.youtubePlaylistImportSupported = !!data.supported
                    libraryView.youtubePlaylistImportMessage = data.message
                        ? String(data.message)
                        : (data.supported ? "" : qsTr("Update PeerPolis Core to import YouTube Music playlists."))
                } else {
                    libraryView.youtubePlaylistImportSupported = false
                    libraryView.youtubePlaylistImportMessage = error && String(error).length > 0
                        ? String(error) : qsTr("Update PeerPolis Core to import YouTube Music playlists.")
                }
                return
            }
            if (requestId === libraryView.reqOfflinePinsId && method === "offline.list") {
                libraryView.reqOfflinePinsId = ""
                if (ok) {
                    libraryView.applyOfflinePinKinds(data)
                    libraryView.applyOfflinePinProvenances(data)
                }
                return
            }
            if (requestId === libraryView.reqOfflineSummaryId && method === "library.offline.summary") {
                libraryView.reqOfflineSummaryId = ""
                if (ok) libraryView.applyOfflineSummary(data)
                return
            }
            if (requestId === libraryView.reqOfflineInventoryId && method === "library.offline.inventory") {
                libraryView.reqOfflineInventoryId = ""
                libraryView.offlineLoading = false
                if (ok) {
                    libraryView.offlineError = ""
                    libraryView.applyOfflineInventory(data)
                } else {
                    libraryView.offlineError = error && String(error).length > 0
                        ? String(error) : qsTr("Could not read the offline inventory.")
                }
                return
            }
            if (requestId === libraryView.reqMirrorStatusId && method === "library.mirror.status") {
                libraryView.reqMirrorStatusId = ""
                if (ok && data) libraryView.mirrorStatus = data
                return
            }
            if (requestId === libraryView.reqImportId && method === "youtube.playlist.resolve") {
                libraryView.reqImportId = ""
                if (ok) {
                    playlistImportDialog.applyYouTubePreview(data)
                } else {
                    playlistImportDialog.applyError(error, coreBridge.lastErrorCode)
                    libraryView.statusMessage = playlistImportDialog.errorText
                    libraryView.statusIsError = true
                }
                return
            }
            if (requestId === libraryView.reqImportId
                    && (method === "library.playlists.import" || method === "youtube.playlist.import")) {
                libraryView.reqImportId = ""
                var committingImport = libraryView.importCommitting
                libraryView.importCommitting = false
                if (ok) {
                    if (committingImport) {
                        playlistImportDialog.applyResult(data)
                        if (data && data.playlist_id && String(data.playlist_id).length > 0) {
                            libraryView.selectedPlaylistId = String(data.playlist_id)
                            libraryView.loadPlaylistTracks(libraryView.selectedPlaylistId)
                        }
                    } else {
                        playlistImportDialog.applyPreview(data)
                    }
                } else {
                    playlistImportDialog.applyError(error, coreBridge.lastErrorCode)
                    libraryView.statusMessage = playlistImportDialog.errorText
                    libraryView.statusIsError = true
                }
                return
            }
            if (requestId === libraryView.reqSmartRulesId && method === "library.playlists.smart.get") {
                libraryView.reqSmartRulesId = ""
                if (ok && data) {
                    playlistDialog.folders = libraryView.folderOptions()
                    playlistDialog.openEdit(data.playlist, data.rules)
                } else {
                    libraryView.statusMessage = String(error || qsTr("The smart playlist rules could not be loaded."))
                    libraryView.statusIsError = true
                }
                return
            }
            if (requestId === libraryView.reqFolderMutationId) {
                libraryView.reqFolderMutationId = ""
                if (!ok) {
                    libraryView.statusMessage = String(error || qsTr("The playlist change could not be saved."))
                    libraryView.statusIsError = true
                }
                libraryView.refreshAll()
                return
            }
            if (!ok) {
                if (requestId === libraryView.reqSyncRunId) {
                    libraryView.syncRunning = false
                    libraryView.statusMessage = error
                    libraryView.statusIsError = true
                } else if (requestId === libraryView.reqExportId || requestId === libraryView.reqSharePlaylistId) {
                    libraryView.statusMessage = error
                    libraryView.statusIsError = true
                }
                return
            }
            if (requestId === libraryView.reqLikedId && method === "library.liked.list") {
                likedSongsModel.setItems(data && data.tracks ? data.tracks : [])
            } else if (requestId === libraryView.reqPlaylistsId && method === "library.playlists.list") {
                var pls = data && data.playlists ? data.playlists : []
                playlistsModel.setItems(pls)
                libraryView.rebuildFolderRows()
                if (pls.length > 0 && libraryView.selectedPlaylistId.length === 0) {
                    libraryView.loadPlaylistTracks(pls[0].id)
                } else if (pls.length === 0) {
                    libraryView.selectedPlaylistId = ""
                    libraryView.selectedPlaylistName = ""
                    playlistTracksModel.clear()
                }
            } else if (requestId === libraryView.reqFoldersId && method === "library.folders.list") {
                foldersModel.setItems(data && data.folders ? data.folders : [])
                libraryView.rebuildFolderRows()
            } else if (requestId === libraryView.reqPlaylistTracksId && method === "library.playlists.tracks") {
                if (data && data.playlist) {
                    libraryView.selectedPlaylistName = data.playlist.name ? data.playlist.name : ""
                    libraryView.selectedPlaylistDesc = data.playlist.description ? data.playlist.description : ""
                    libraryView.selectedPlaylistKind = data.playlist.kind ? String(data.playlist.kind) : "static"
                }
                playlistTracksModel.setItems(data && data.tracks ? data.tracks : [])
            } else if (requestId === libraryView.reqAlbumsId && method === "library.savedAlbums.list") {
                savedAlbumsModel.setItems(data && data.albums ? data.albums : [])
            } else if (requestId === libraryView.reqArtistsId && method === "library.followedArtists.list") {
                followedArtistsModel.setItems(data && data.artists ? data.artists : [])
            } else if (requestId === libraryView.reqExportId && method === "library.playlists.export") {
                if (data) {
                    libraryView.exportPreviewTitle = (data.filename ? data.filename : "playlist") + " (" + (data.format ? data.format.toUpperCase() : "") + ")"
                    libraryView.exportPreviewContent = data.content ? data.content : ""
                    exportDialog.open()
                }
            } else if (requestId === libraryView.reqSyncStatusId && method === "library.sync.status") {
                libraryView.syncStatus = data
            } else if (requestId === libraryView.reqSyncRunId && method === "library.sync.run") {
                libraryView.syncRunning = false
                if (data && data.status) {
                    libraryView.syncStatus = data.status
                }
                if (data && data.warning && data.warning.length > 0) {
                    libraryView.statusMessage = data.warning
                    libraryView.statusIsError = false
                } else {
                    var merged = data && data.merge && data.merge.total_changes_applied ? data.merge.total_changes_applied : 0
                    libraryView.statusMessage = merged > 0
                        ? qsTr("Tier 0 sync complete (%1 remote changes merged).").arg(merged)
                        : qsTr("Tier 0 Self-Group sync complete (ISOLATED).")
                    libraryView.statusIsError = false
                }
                libraryView.refreshAll()
            } else if (requestId === libraryView.reqShareGroupsId && method === "groups.list") {
                libraryView.shareTargetGroups = data && data.groups ? data.groups : []
                if (libraryView.shareTargetType === "group" && libraryView.shareTargetGroups.length > 0 && libraryView.shareTargetId.length === 0) {
                    libraryView.shareTargetId = libraryView.shareTargetGroups[0].group_id
                }
            } else if (requestId === libraryView.reqShareChannelsId && method === "channels.list") {
                libraryView.shareTargetChannels = data && data.channels ? data.channels : []
            } else if (requestId === libraryView.reqSharePlaylistId && method === "library.playlists.shareToGroup") {
                libraryView.statusMessage = qsTr("Shared playlist \"%1\" (%2).")
                    .arg(libraryView.selectedPlaylistName)
                    .arg(data && data.swarm_visibility ? data.swarm_visibility : "ISOLATED")
                libraryView.statusIsError = false
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "library.updated") {
                libraryView.refreshAll()
            } else if (eventType === "library.sync.updated") {
                libraryView.refreshSyncStatus()
            } else if (eventType === "offline.updated") {
                if (libraryView.hasBridge && coreBridge.coreConnected) {
                    libraryView.reqOfflinePinsId = coreBridge.callAsyncParams("offline.list", {})
                }
            } else if (eventType === "library.mirror.updated") {
                if (libraryView.hasBridge && coreBridge.coreConnected) {
                    libraryView.reqMirrorStatusId = coreBridge.callAsyncParams("library.mirror.status", {})
                }
            }
        }
    }

    // Create Playlist Dialog
    Dialog {
        id: createPlaylistDialog
        title: qsTr("Create Playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 380
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            TextField {
                id: newPlNameField
                objectName: "libraryCreatePlaylistNameField"
                Layout.fillWidth: true
                placeholderText: qsTr("Playlist name")
                Accessible.name: qsTr("Playlist name")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            TextField {
                id: newPlDescField
                objectName: "libraryCreatePlaylistDescriptionField"
                Layout.fillWidth: true
                placeholderText: qsTr("Optional description")
                Accessible.name: qsTr("Playlist description")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onAccepted: {
            var n = newPlNameField.text.trim()
            if (n.length > 0 && libraryView.hasBridge) {
                coreBridge.callAsyncParams("library.playlists.create", {
                    name: n,
                    description: newPlDescField.text.trim()
                })
                newPlNameField.text = ""
                newPlDescField.text = ""
            }
        }
    }

    // Rename Playlist Dialog
    Dialog {
        id: renamePlaylistDialog
        title: qsTr("Rename Playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 380
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            TextField {
                id: renamePlNameField
                objectName: "libraryRenamePlaylistNameField"
                Layout.fillWidth: true
                text: libraryView.selectedPlaylistName
                Accessible.name: qsTr("Playlist name")
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            TextField {
                id: renamePlDescField
                objectName: "libraryRenamePlaylistDescriptionField"
                Layout.fillWidth: true
                text: libraryView.selectedPlaylistDesc
                placeholderText: qsTr("Description")
                Accessible.name: qsTr("Playlist description")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onAccepted: {
            var n = renamePlNameField.text.trim()
            if (n.length > 0 && libraryView.selectedPlaylistId.length > 0 && libraryView.hasBridge) {
                coreBridge.callAsyncParams("library.playlists.rename", {
                    playlist_id: libraryView.selectedPlaylistId,
                    name: n,
                    description: renamePlDescField.text.trim()
                })
            }
        }
    }

    PlaylistDialog {
        id: playlistDialog
        objectName: "playlistDialog"
        bridgeAvailable: libraryView.hasBridge && coreBridge.coreConnected
        onSaved: function(playlistId) {
            libraryView.refreshAll()
            if (playlistId.length > 0) libraryView.loadPlaylistTracks(playlistId)
        }
    }

    Menu {
        id: folderActionsMenu
        objectName: "libraryFolderMenu"
        property string folderId: ""
        property string folderName: ""

        MenuItem {
            objectName: "libraryFolderRenameItem"
            text: qsTr("Rename folder…")
            Accessible.description: qsTr("Changes the folder name without moving any playlist")
            onTriggered: {
                folderNameDialog.folderId = folderActionsMenu.folderId
                folderNameDialog.fieldText = folderActionsMenu.folderName
                folderNameDialog.open()
            }
        }
        MenuItem {
            objectName: "libraryFolderDeleteItem"
            text: qsTr("Delete folder…")
            Accessible.description: qsTr("Moves the folder's direct playlists and subfolders to the top level")
            onTriggered: {
                folderDeleteDialog.folderId = folderActionsMenu.folderId
                folderDeleteDialog.folderName = folderActionsMenu.folderName
                folderDeleteDialog.open()
            }
        }
    }

    Dialog {
        id: folderNameDialog
        objectName: "libraryFolderNameDialog"
        property string folderId: ""
        property string fieldText: ""
        title: folderId.length > 0 ? qsTr("Rename folder") : qsTr("New folder")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 380
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle { radius: Theme.radiusMd; color: Theme.bgElevated; border.color: Theme.borderSubtle }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm
            Label { text: qsTr("Folder name"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            TextField {
                id: folderNameField
                objectName: "libraryFolderNameField"
                Layout.fillWidth: true
                text: folderNameDialog.fieldText
                placeholderText: qsTr("Folder name")
                Accessible.name: qsTr("Folder name")
                Accessible.description: qsTr("Shown in the playlist folder tree")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                onTextEdited: folderNameDialog.fieldText = text
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onOpened: folderNameField.text = folderNameDialog.fieldText
        onAccepted: {
            var name = folderNameDialog.fieldText.trim()
            if (name.length === 0 || !libraryView.hasBridge) return
            if (folderNameDialog.folderId.length > 0) {
                libraryView.reqFolderMutationId = coreBridge.callAsyncParams("library.folders.rename", {
                    folder_id: folderNameDialog.folderId,
                    name: name
                })
            } else {
                libraryView.reqFolderMutationId = coreBridge.callAsyncParams("library.folders.create", {
                    name: name,
                    parent_id: ""
                })
            }
        }
    }

    Dialog {
        id: folderDeleteDialog
        objectName: "libraryFolderDeleteDialog"
        property string folderId: ""
        property string folderName: ""
        title: qsTr("Delete folder")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 420
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle { radius: Theme.radiusMd; color: Theme.bgElevated; border.color: Theme.borderSubtle }

        contentItem: Label {
            Layout.fillWidth: true
            text: qsTr("Delete folder “%1”? Its direct playlists and subfolders move to the top level. Nothing is deleted from your library.").arg(folderDeleteDialog.folderName)
            color: Theme.textPrimary
            wrapMode: Text.Wrap
            Accessible.name: text
        }

        onAccepted: {
            if (folderDeleteDialog.folderId.length === 0 || !libraryView.hasBridge) return
            libraryView.reqFolderMutationId = coreBridge.callAsyncParams("library.folders.delete", {
                folder_id: folderDeleteDialog.folderId
            })
        }
    }

    Dialog {
        id: movePlaylistDialog
        objectName: "libraryMovePlaylistDialog"
        property string playlistId: ""
        property string playlistName: ""
        property string targetFolderId: ""
        title: qsTr("Move “%1” to a folder").arg(playlistName)
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 380
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle { radius: Theme.radiusMd; color: Theme.bgElevated; border.color: Theme.borderSubtle }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm
            Label { text: qsTr("Folder"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            ComboBox {
                id: moveFolderCombo
                objectName: "libraryMovePlaylistFolderCombo"
                Layout.fillWidth: true
                model: libraryView.folderOptions()
                textRole: "name"
                Accessible.name: qsTr("Destination folder")
                Accessible.description: qsTr("Folder that will contain this playlist")
                onActivated: function(index) {
                    var options = libraryView.folderOptions()
                    movePlaylistDialog.targetFolderId = String(options[Math.max(0, Math.min(options.length - 1, index))].id)
                }
            }
        }

        onOpened: {
            targetFolderId = ""
            moveFolderCombo.currentIndex = 0
        }
        onAccepted: libraryView.movePlaylistToFolder(playlistId, targetFolderId)
    }

    // Export Preview Dialog (M3U / JSON)
    Dialog {
        id: exportDialog
        title: qsTr("Exported Playlist: %1").arg(libraryView.exportPreviewTitle)
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 520
        height: 380
        standardButtons: Dialog.Close

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ScrollView {
            clip: true
            TextArea {
                objectName: "libraryExportPreviewArea"
                readOnly: true
                selectByMouse: true
                text: libraryView.exportPreviewContent
                Accessible.name: qsTr("Exported playlist preview")
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
            }
        }
    }

    TagEditDialog {
        id: tagEditDialog
        supported: libraryView.hasBridge
        onDuplicateReviewRequested: duplicateReviewDialog.openDialog()
        onSaved: libraryView.refreshAll()
    }

    DuplicateReviewDialog {
        id: duplicateReviewDialog
        supported: libraryView.hasBridge
        onClosed: libraryView.refreshAll()
    }

    PlaylistImportDialog {
        id: playlistImportDialog
        bridgeAvailable: libraryView.hasBridge && coreBridge.coreConnected
        youtubeImportSupported: libraryView.youtubePlaylistImportSupported
        youtubeImportMessage: libraryView.youtubePlaylistImportMessage
        onFileSelected: function(localPath) { libraryView.requestImportPreview(localPath) }
        onYoutubePreviewRequested: function(source, cursor, limit) {
            libraryView.requestYouTubePreview(source, cursor, limit)
        }
        onCommitRequested: libraryView.requestImportCommit()
    }

    // Share Playlist to Group or Channel Dialog
    Dialog {
        id: sharePlaylistDialog
        title: qsTr("Share Playlist \"%1\"").arg(libraryView.selectedPlaylistName)
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 460
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Button {
                    objectName: "libraryShareTargetGroupButton"
                    text: qsTr("PeerPolis Group")
                    Accessible.name: qsTr("Share to a PeerPolis group")
                    Accessible.description: qsTr("Shares the playlist with the chosen group using that group's swarm visibility")
                    HoverToolTip { text: qsTr("Share this playlist to a PeerPolis group") }
                    Accessible.checkable: true
                    Accessible.checked: libraryView.shareTargetType === "group"
                    onClicked: {
                        libraryView.shareTargetType = "group"
                        libraryView.shareTargetId = libraryView.shareTargetGroups.length > 0 ? libraryView.shareTargetGroups[0].group_id : ""
                        libraryView.shareVisibility = libraryView.shareTargetAllowedVisibilities[0]
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: libraryView.shareTargetType === "group" ? Theme.textPrimary : Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: parent.text
                        color: libraryView.shareTargetType === "group" ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: libraryView.shareTargetType === "group"
                        leftPadding: 12; rightPadding: 12
                    }
                }

                Button {
                    objectName: "libraryShareTargetChannelButton"
                    text: qsTr("Push Channel")
                    Accessible.name: qsTr("Share to a PeerPolis channel")
                    Accessible.description: qsTr("Publishes the playlist to the chosen channel with optional release notes")
                    HoverToolTip { text: qsTr("Push this playlist to a PeerPolis channel") }
                    Accessible.checkable: true
                    Accessible.checked: libraryView.shareTargetType === "channel"
                    onClicked: {
                        libraryView.shareTargetType = "channel"
                        libraryView.shareTargetId = libraryView.shareTargetChannels.length > 0 ? libraryView.shareTargetChannels[0].channel_id : ""
                        libraryView.shareVisibility = libraryView.shareTargetAllowedVisibilities[0]
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: libraryView.shareTargetType === "channel" ? Theme.textPrimary : Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: parent.text
                        color: libraryView.shareTargetType === "channel" ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: libraryView.shareTargetType === "channel"
                        leftPadding: 12; rightPadding: 12
                    }
                }
            }

            ComboBox {
                objectName: "libraryShareDestinationCombo"
                Layout.fillWidth: true
                model: libraryView.shareTargetType === "channel" ? libraryView.shareTargetChannels : libraryView.shareTargetGroups
                textRole: "name"
                Accessible.name: qsTr("Share destination")
                Accessible.description: qsTr("Chooses the group or channel that receives this playlist")
                onActivated: function(idx) {
                    var list = libraryView.shareTargetType === "channel" ? libraryView.shareTargetChannels : libraryView.shareTargetGroups
                    if (idx >= 0 && idx < list.length) {
                        libraryView.shareTargetId = libraryView.shareTargetType === "channel" ? list[idx].channel_id : list[idx].group_id
                        var allowed = libraryView.shareTargetAllowedVisibilities
                        if (allowed.indexOf(libraryView.shareVisibility) < 0) {
                            libraryView.shareVisibility = allowed[0]
                        }
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: 110
                    text: qsTr("Swarm Visibility:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: visibilityCombo
                    objectName: "libraryShareVisibilityCombo"
                    Layout.fillWidth: true
                    model: libraryView.shareTargetAllowedVisibilities
                    enabled: !libraryView.shareTargetLockedIsolated && libraryView.shareTargetAllowedVisibilities.length > 1
                    currentIndex: Math.max(0, libraryView.shareTargetAllowedVisibilities.indexOf(libraryView.shareVisibility))
                    Accessible.name: qsTr("Swarm visibility")
                    Accessible.description: visibilityCombo.enabled ? "" : libraryView.shareTargetLockReason
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < libraryView.shareTargetAllowedVisibilities.length) {
                            libraryView.shareVisibility = libraryView.shareTargetAllowedVisibilities[idx]
                        }
                    }
                    HoverToolTip {
                        text: libraryView.shareTargetLockReason
                        tooltipEnabled: !visibilityCombo.enabled && libraryView.shareTargetLockReason.length > 0
                    }
                }
            }

            RowLayout {
                visible: libraryView.shareTargetLockedIsolated && libraryView.shareTargetLockReason.length > 0
                Layout.fillWidth: true
                spacing: 4
                Icon {
                    name: "lock"
                    size: Theme.iconXs
                    color: Theme.visibilityIsolated
                }
                Label {
                    Layout.fillWidth: true
                    text: libraryView.shareTargetLockReason
                    color: Theme.visibilityIsolated
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            TextField {
                objectName: "libraryShareReleaseNotesField"
                visible: libraryView.shareTargetType === "channel"
                Layout.fillWidth: true
                text: libraryView.shareReleaseNotes
                onTextEdited: libraryView.shareReleaseNotes = text
                placeholderText: qsTr("Optional release notes")
                Accessible.name: qsTr("Release notes")
                Accessible.description: qsTr("Notes attached to the channel release for subscribers")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            CheckBox {
                id: sharePlProactiveChk
                objectName: "libraryShareProactiveSeedCheck"
                checked: libraryView.shareProactiveSeed
                onToggled: libraryView.shareProactiveSeed = checked
                text: qsTr("Request proactive pool seeding")
                Accessible.description: qsTr("Asks the group pool to keep this playlist seeded after sharing")
                contentItem: Label {
                    text: sharePlProactiveChk.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    leftPadding: sharePlProactiveChk.indicator.width + sharePlProactiveChk.spacing
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }

        onAccepted: {
            if (!libraryView.hasBridge || libraryView.selectedPlaylistId.length === 0 || !libraryView.selectedShareTarget) return
            var params = {
                playlist_id: libraryView.selectedPlaylistId,
                swarm_visibility: libraryView.shareTargetLockedIsolated ? "ISOLATED" : libraryView.shareVisibility,
                request_proactive_seed: libraryView.shareProactiveSeed
            }
            if (libraryView.shareTargetType === "channel") {
                params.channel_id = libraryView.selectedShareTarget.channel_id
                params.release_notes = libraryView.shareReleaseNotes.trim()
            } else {
                params.group_id = libraryView.selectedShareTarget.group_id
            }
            libraryView.reqSharePlaylistId = coreBridge.callAsyncParams("library.playlists.shareToGroup", params)
        }
    }

    ColumnLayout {
        width: libraryView.availableWidth
        spacing: Theme.spaceLg

        // Header + Sub-tabs
        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceMd

            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    width: Math.min(implicitWidth, parent ? parent.width : implicitWidth)
                    text: qsTr("Your Library")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }

                // Offline Storage Stats Pill
                Rectangle {
                    visible: libraryView.offlineStats && Number(libraryView.offlineStats.pinned_count || 0) > 0
                    implicitHeight: 30
                    implicitWidth: offStatsRow.implicitWidth + 16
                    radius: Theme.radiusPill
                    color: Theme.bgElevated
                    border.color: Theme.accent
                    border.width: 1

                    RowLayout {
                        id: offStatsRow
                        anchors.centerIn: parent
                        spacing: 4
                        Icon {
                            name: "download"
                            size: Theme.iconXs
                            color: Theme.accent
                        }
                        Label {
                            text: qsTr("%1 pinned • %2")
                                .arg(libraryView.offlineStats ? Number(libraryView.offlineStats.pinned_count || 0) : 0)
                                .arg(libraryView.formatBytes(libraryView.offlineStats ? libraryView.offlineStats.total_bytes : 0))
                            color: Theme.accent
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                    }
                }

                // Remote-Daemon Mirror Status Pill (UI Milestone 27.2)
                Rectangle {
                    id: libraryMirrorStatusBadge
                    objectName: "libraryMirrorStatusBadge"
                    property bool hintStateBearing: true
                    readonly property bool active: !!(libraryView.mirrorStatus
                        && libraryView.mirrorStatus.local_daemon === false
                        && libraryView.mirrorStatus.mirror_active === true)
                    readonly property int mirrorItemCount: libraryView.mirrorStatus && libraryView.mirrorStatus.stats
                        ? Number(libraryView.mirrorStatus.stats.present_items || libraryView.mirrorStatus.stats.total_items || 0)
                        : 0
                    readonly property double mirrorBytes: libraryView.mirrorStatus && libraryView.mirrorStatus.stats
                        ? Number(libraryView.mirrorStatus.stats.total_bytes || 0)
                        : 0
                    readonly property string stateName: active
                        ? qsTr("Mirror: %1 items • %2").arg(mirrorItemCount).arg(libraryView.formatBytes(mirrorBytes))
                        : qsTr("Mirror dormant")
                    readonly property string stateHint: active
                        ? qsTr("Remote-daemon library mirror is active with %1 item(s) (%2) stored locally on this device.")
                            .arg(mirrorItemCount).arg(libraryView.formatBytes(mirrorBytes))
                        : qsTr("Remote-daemon library mirror is dormant because peerpolisd runs on this machine or mirroring is disabled.")
                    visible: active
                    implicitHeight: 30
                    implicitWidth: mirrorStatusLbl.implicitWidth + 16
                    radius: Theme.radiusPill
                    color: Theme.bgElevated
                    border.color: Theme.accent
                    border.width: 1
                    Accessible.role: Accessible.StaticText
                    Accessible.name: libraryMirrorStatusBadge.stateName
                    Accessible.description: libraryMirrorStatusBadge.stateHint

                    Label {
                        id: mirrorStatusLbl
                        anchors.centerIn: parent
                        text: libraryMirrorStatusBadge.stateName
                        color: Theme.accent
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        Accessible.ignored: true
                    }

                    HoverToolTip {
                        text: libraryMirrorStatusBadge.stateHint
                        tooltipEnabled: libraryMirrorStatusBadge.visible
                    }
                }

            }

            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                // Offline-Only Filter Toggle
                Button {
                    id: offlineOnlyBtn
                    objectName: "libraryOfflineOnlyButton"
                    leftPadding: 12
                    rightPadding: 12
                    text: qsTr("Offline Only")
                    Accessible.name: qsTr("Show only tracks available offline")
                    Accessible.checkable: true
                    Accessible.checked: libraryView.offlineOnlyFilter
                    HoverToolTip { text: qsTr("Hide tracks that are not saved offline") }
                    onClicked: libraryView.offlineOnlyFilter = !libraryView.offlineOnlyFilter
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: libraryView.offlineOnlyFilter
                            ? Theme.tintColor(Theme.accent, 0.24)
                            : (offlineOnlyBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: libraryView.offlineOnlyFilter ? Theme.accent : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: RowLayout {
                        spacing: 4
                        Icon {
                            visible: libraryView.offlineOnlyFilter
                            name: "check"
                            size: Theme.iconXs
                            color: Theme.accent
                        }
                        Label {
                            text: offlineOnlyBtn.text
                            color: libraryView.offlineOnlyFilter ? Theme.accent : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: libraryView.offlineOnlyFilter
                            elide: Text.ElideRight
                        }
                    }
                }

                // Pin-kind filter (UI Milestone 27): stacks with the offline-only toggle.
                ComboBox {
                    id: libraryPinKindFilterBox
                    objectName: "libraryPinKindFilter"
                    width: 140
                    model: [qsTr("All pins"), qsTr("Downloaded"), qsTr("Auto-cache"), qsTr("Prefetch")]
                    Accessible.name: qsTr("Filter library tracks by pin kind")
                    Accessible.description: qsTr("Show only deliberate downloads, auto-cached tracks, or prefetched tracks")
                    HoverToolTip { text: qsTr("Filter by how this track was saved offline") }
                    onActivated: {
                        var values = ["all", "deliberate", "auto_cache", "prefetch"]
                        libraryView.pinKindFilter = values[Math.max(0, Math.min(values.length - 1, index))]
                    }
                }

                Button {
                    id: newPlaylistBtn
                    objectName: "libraryNewPlaylistButton"
                    text: qsTr("+ New Playlist")
                    Accessible.name: qsTr("Create a playlist")
                    onClicked: libraryView.openCreatePlaylist(false)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: newPlaylistBtn.hovered ? Theme.accentHover : Theme.accent
                    }
                    contentItem: Label {
                        text: newPlaylistBtn.text
                        color: Theme.bgCanvas
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                    }
                }

                Button {
                    id: newSmartPlaylistBtn
                    objectName: "libraryNewSmartPlaylistButton"
                    text: qsTr("+ Smart Playlist")
                    Accessible.name: qsTr("Create a smart playlist")
                    Accessible.description: qsTr("A smart playlist updates itself from rules over your library")
                    onClicked: libraryView.openCreatePlaylist(true)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: newSmartPlaylistBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: Theme.accent
                    }
                    contentItem: Label {
                        text: newSmartPlaylistBtn.text
                        color: Theme.accent
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                    }
                }

                Button {
                    id: newFolderBtn
                    objectName: "libraryNewFolderButton"
                    text: qsTr("+ New Folder")
                    Accessible.name: qsTr("Create a playlist folder")
                    Accessible.description: qsTr("Folders group playlists; they never move your music files")
                    onClicked: {
                        folderNameDialog.folderId = ""
                        folderNameDialog.fieldText = ""
                        folderNameDialog.open()
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: newFolderBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: newFolderBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                    }
                }

                Button {
                    objectName: "libraryCurateButton"
                    text: qsTr("Curate Library…")
                    enabled: libraryView.hasBridge && coreBridge.coreConnected
                    Accessible.name: qsTr("Curate library tags, artwork and duplicates")
                    Accessible.description: qsTr("Edit library metadata, replace album artwork or review duplicate copies")
                    onClicked: tagEditDialog.openFor(null)
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                }

                Button {
                    objectName: "libraryPlaylistsImportButton"
                    text: qsTr("Import Playlist…")
                    enabled: libraryView.hasBridge && coreBridge.coreConnected
                    Accessible.name: qsTr("Import a playlist file")
                    Accessible.description: qsTr("Choose an M3U, M3U8 or JSON playlist, preview its entries, then add them to a playlist")
                    onClicked: libraryView.openImportDialog("")
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                }

                Button {
                    objectName: "libraryMigrationWizardButton"
                    text: qsTr("Bring Your Library…")
                    enabled: libraryView.hasBridge && coreBridge.coreConnected
                    Accessible.name: qsTr("Open the library migration wizard")
                    Accessible.description: qsTr("Import a Spotify or YouTube Music export with a guided preview and report")
                    HoverToolTip { text: qsTr("Import a Spotify or YouTube Music export with a guided preview and report") }
                    onClicked: libraryView.openMigrationWizardRequested()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                }

                Button {
                    objectName: "libraryYouTubeImportButton"
                    visible: libraryView.youtubePlaylistImportSupported
                    text: qsTr("Import from YouTube Music…")
                    enabled: libraryView.hasBridge && coreBridge.coreConnected
                    Accessible.name: qsTr("Import a public YouTube Music playlist")
                    Accessible.description: qsTr("Paste a public playlist link, preview its matched tracks, then create or append a playlist")
                    HoverToolTip { text: qsTr("Resolves and matches the playlist without downloading or pinning tracks") }
                    onClicked: libraryView.openYouTubeImportDialog("")
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                }

                Label {
                    id: libraryYouTubeImportNoticeLabel
                    objectName: "libraryYouTubeImportNotice"
                    property bool hintStateBearing: true
                    readonly property string stateName: qsTr("YouTube Music playlist import availability")
                    readonly property string stateHint: libraryView.youtubePlaylistImportMessage.length > 0
                        ? libraryView.youtubePlaylistImportMessage : qsTr("Update PeerPolis Core to import YouTube Music playlists.")
                    visible: !libraryView.youtubePlaylistImportSupported
                    text: stateHint
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    width: Math.min(260, parent ? parent.width : 260)
                    Accessible.name: stateName
                    Accessible.description: stateHint
                    HoverToolTip { text: libraryYouTubeImportNoticeLabel.stateHint }
                }
            }

            // Tier 0 Self-Group Multi-Device Sync Bar
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: syncBarRow.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusMd
                color: Theme.bgElevated
                border.color: Theme.borderSubtle

                RowLayout {
                    id: syncBarRow
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    spacing: Theme.spaceSm

                    VisibilityBadge {
                        visibilityMode: "ISOLATED"
                        compact: true
                    }

                    ColumnLayout {
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        spacing: 1

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Tier 0 Self-Group Sync (Personal Multi-Device Backup)")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        Label {
                            Layout.fillWidth: true
                            text: {
                                if (!libraryView.syncStatus) return qsTr("Exports Liked Songs, Playlists, Favorite Albums & Followed Artists strictly to GROUP_TIER_SELF.")
                                var last = libraryView.syncStatus.last_sync_at_unix && libraryView.hasBridge
                                    ? coreBridge.formatUnixTimestamp(libraryView.syncStatus.last_sync_at_unix)
                                    : qsTr("Not synced yet")
                                var grp = libraryView.syncStatus.self_group_name
                                    ? libraryView.syncStatus.self_group_name
                                    : qsTr("Tier 0 Self-Group")
                                return qsTr("%1  •  Last sync: %2").arg(grp).arg(last)
                            }
                            color: Theme.textMuted
                            font.pixelSize: 11
                            elide: Text.ElideRight
                        }
                    }

                    Button {
                        id: tier0SyncBtn
                        objectName: "librarySyncDevicesButton"
                        enabled: !libraryView.syncRunning && libraryView.hasBridge && coreBridge.coreConnected
                        text: libraryView.syncRunning ? qsTr("Syncing...") : qsTr("Sync Across My Devices")
                        Accessible.name: qsTr("Sync your library across your devices")
                        Accessible.description: qsTr("Exports liked songs, playlists, favorite albums, and followed artists to your Tier 0 Self-Group and merges remote changes")
                        onClicked: libraryView.runTier0Sync()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: tier0SyncBtn.enabled ? (tier0SyncBtn.hovered ? Theme.bgHover : Theme.bgSurface) : Theme.bgSurface
                            border.color: tier0SyncBtn.enabled ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: tier0SyncBtn.text
                            color: tier0SyncBtn.enabled ? Theme.accent : Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }
                }
            }

            // Library Feedback Banner
            Rectangle {
                visible: libraryView.statusMessage.length > 0
                Layout.fillWidth: true
                implicitHeight: libStatusRow.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: libraryView.statusIsError ? Theme.tintColor(Theme.statusError, 0.18) : Theme.tintColor(Theme.accent, 0.16)
                border.color: libraryView.statusIsError ? Theme.statusError : Theme.accent

                RowLayout {
                    id: libStatusRow
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    Label {
                        Layout.fillWidth: true
                        text: libraryView.statusMessage
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                    ToolButton {
                        objectName: "libraryStatusDismissButton"
                        text: "×"
                        Accessible.name: qsTr("Dismiss this message")
                        HoverToolTip { text: qsTr("Dismiss this message") }
                        onClicked: libraryView.statusMessage = ""
                        contentItem: Label { text: parent.text; color: Theme.textSecondary }
                        background: Rectangle { color: "transparent" }
                    }
                }
            }

            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Repeater {
                    model: [
                        { key: "all", label: qsTr("All") },
                        { key: "offline", label: qsTr("Offline (%1)").arg(libraryView.offlineSummary !== null && libraryView.offlineSummary.tracks !== undefined ? Number(libraryView.offlineSummary.tracks) : 0) },
                        { key: "liked", label: qsTr("Liked Songs (%1)").arg(likedSongsModel.count) },
                        { key: "playlists", label: qsTr("Playlists (%1)").arg(playlistsModel.count) },
                        { key: "albums", label: qsTr("Favorite Albums (%1)").arg(savedAlbumsModel.count) },
                        { key: "artists", label: qsTr("Followed Artists (%1)").arg(followedArtistsModel.count) }
                    ]

                    delegate: Button {
                        id: libTabBtn
                        objectName: "libraryTab_" + (modelData && modelData.key ? modelData.key : "")
                        required property var modelData
                        readonly property bool selected: libraryView.activeTab === modelData.key

                        text: modelData.label
                        implicitHeight: 32
                        Accessible.checkable: true
                        Accessible.checked: libTabBtn.selected
                        onClicked: {
                            libraryView.activeTab = modelData.key
                            if (modelData.key === "offline") libraryView.loadOfflineInventory()
                        }

                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: libTabBtn.selected
                                ? Theme.textPrimary
                                : (libTabBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: libTabBtn.text
                            color: libTabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: libTabBtn.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        // Section Containers ("All" shows all four simultaneously; dedicated tabs isolate one section)
        ColumnLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            // UI Milestone 69: empty-library migration entry point.
            Rectangle {
                objectName: "libraryMigrationBanner"
                Layout.fillWidth: true
                visible: libraryView.hasBridge && likedSongsModel.count === 0 && playlistsModel.count === 0
                implicitHeight: migrationBannerCol.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusMd
                color: Theme.tintColor(Theme.bgElevated, 0.7)
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    id: migrationBannerCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceXs

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Bring your library")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontMd
                        font.bold: true
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Your library is empty. Import a Spotify data export or a YouTube Music Takeout, or start with a playlist file.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Button {
                        objectName: "libraryMigrationEmptyButton"
                        text: qsTr("Bring your library…")
                        enabled: libraryView.hasBridge && coreBridge.coreConnected
                        Accessible.name: qsTr("Open the library migration wizard")
                        Accessible.description: qsTr("Guides an import from a Spotify or YouTube Music export")
                        HoverToolTip { text: qsTr("Guides an import from a Spotify or YouTube Music export") }
                        onClicked: libraryView.openMigrationWizardRequested()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent; border.color: Theme.accent }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: 12; rightPadding: 12 }
                    }
                }
            }

            // SECTION 1: Liked Songs
            LibrarySectionCard {
                id: likedSectionCard
                visible: libraryView.activeTab === "all" || libraryView.activeTab === "liked"
                sectionKey: "liked"
                title: qsTr("Liked Songs")
                itemCount: likedSongsModel.count
                previewLimit: libraryView.allPreviewLimit
                emptyText: qsTr("No liked songs yet. Click the heart icon on any track to save it here.")
                filteredEmpty: likedSongsModel.count > 0 && libraryView.visibleTrackCount(likedSongsModel) === 0
                collapsed: libraryView.isSectionCollapsed("liked")
                collapsible: libraryView.activeTab === "all"
                showViewAll: libraryView.activeTab === "all"
                onToggleCollapsed: libraryView.toggleSectionCollapsed("liked")
                onViewAllClicked: libraryView.activeTab = "liked"

                Flow {
                    visible: libraryView.activeTab === "liked"
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    TextField {
                        id: likedFilterField
                        objectName: "libraryLikedFilterField"
                        width: Math.min(340, Math.max(180, parent ? parent.width : 340))
                        placeholderText: qsTr("Filter liked songs...")
                        Accessible.name: qsTr("Filter liked songs")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        onTextEdited: {
                            libraryView.likedFilter = text
                            libraryLikedList.reset()
                            if (libraryView.hasBridge && coreBridge.coreConnected) {
                                libraryView.reqLikedId = coreBridge.callAsyncParams("library.liked.list", {
                                    query: libraryView.likedFilter,
                                    limit: 200
                                })
                            }
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: Theme.bgElevated
                            border.color: Theme.borderSubtle
                        }
                    }

                    Button {
                        id: playLikedBtn
                        objectName: "libraryLikedPlayAllButton"
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                        enabled: likedSongsModel.count > 0
                        Accessible.name: qsTr("Play all liked songs")
                        HoverToolTip { text: qsTr("Play the liked list from the first track") }
                        onClicked: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), 0, false)
                        background: Rectangle { radius: Theme.radiusPill; color: playLikedBtn.enabled ? Theme.accent : Theme.bgElevated }
                        contentItem: RowLayout {
                            spacing: 4
                            Icon {
                                name: "play_arrow"
                                size: Theme.iconSm
                                color: playLikedBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                            }
                            Label {
                                text: qsTr("Play All")
                                color: playLikedBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                font.bold: true
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }
                        }
                    }

                    Button {
                        id: shuffleLikedBtn
                        objectName: "libraryLikedShuffleButton"
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                        enabled: likedSongsModel.count > 0
                        Accessible.name: qsTr("Shuffle liked songs")
                        HoverToolTip { text: qsTr("Play the liked list in shuffled order") }
                        onClicked: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), 0, true)
                        background: Rectangle { radius: Theme.radiusPill; color: shuffleLikedBtn.hovered ? Theme.bgHover : Theme.bgElevated; border.color: Theme.borderSubtle }
                        contentItem: RowLayout {
                            spacing: 4
                            Icon {
                                name: "shuffle"
                                size: Theme.iconSm
                                color: Theme.textPrimary
                            }
                            Label {
                                text: qsTr("Shuffle")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }
                        }
                    }

                    Button {
                        id: offlineLikedBtn
                        objectName: "libraryLikedOfflineButton"
                        readonly property bool pinned: libraryView.scopeTracksComplete("liked", "liked", likedSongsModel)
                        readonly property var progress: libraryView.scopeProgress("liked", "liked")
                        enabled: likedSongsModel.count > 0 && !libraryView.scopeActive("liked", "liked")
                        text: progress && progress.progress_text ? progress.progress_text
                            : (pinned ? qsTr("↓ Offline ✓") : qsTr("↓ Download for Offline"))
                        Accessible.name: pinned
                            ? qsTr("Remove the offline copy of these liked songs")
                            : qsTr("Download these liked songs for offline use")
                        Accessible.description: pinned
                            ? qsTr("Deletes the PeerPolis-managed offline files for liked songs")
                            : ""
                        HoverToolTip {
                            text: offlineLikedBtn.pinned
                                ? qsTr("Remove the offline copy of these liked songs")
                                : qsTr("Download these liked songs for offline use")
                        }
                        onClicked: {
                            if (pinned) {
                                libraryView.unpinOfflineRequested("liked", "liked", "")
                            } else {
                                libraryView.pinOfflineRequested("liked", "liked", libraryView.modelToTrackList(likedSongsModel))
                            }
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: offlineLikedBtn.pinned ? Theme.tintColor(Theme.accent, 0.22) : (offlineLikedBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                            border.color: offlineLikedBtn.pinned ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: offlineLikedBtn.text
                            color: offlineLikedBtn.pinned ? Theme.accent : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: offlineLikedBtn.pinned
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }

                KeyboardList {
                    id: libraryLikedList
                    visible: likedSongsModel.count > 0 && !likedSectionCard.filteredEmpty
                    Layout.fillWidth: true
                    listId: "libraryLiked"
                    region: "content"
                    accessibleTitle: qsTr("Liked Songs")
                    flickable: libraryView.contentItem
                    count: likedSongsModel.count
                    itemAt: function(i) { return likedSongsModel.get(i) }
                    payloadAt: function(i) {
                        var it = likedSongsModel.get(i)
                        if (!it) return null
                        return {
                            kind: "track",
                            track: it,
                            trackKey: libraryView.canonicalTrackKey(it),
                            title: it.title ? String(it.title) : "",
                            artist: it.artist_name ? String(it.artist_name) : ""
                        }
                    }
                    onActivated: function(i, it) {
                        libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), i, false)
                    }
                    onMenuRequested: function(i, it, rowItem) {
                        if (rowItem && typeof rowItem.openTrackMenu === "function") {
                            rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                        }
                    }

                    Repeater {
                        model: likedSongsModel
                        delegate: RowLayout {
                            id: likedTrackWrapper
                            required property int index
                            required property var item
                            required property var title
                            required property var artistName
                            required property var artistMbid
                            required property var albumTitle
                            required property var coverUrl
                            required property var durationMs
                            required property var durationText
                            required property var availabilityTier

                            function openTrackMenu(x, y) {
                                likedTrackRow.openTrackMenu(x, y)
                            }

                            visible: libraryView.rowVisible(item)
                                && (libraryView.activeTab !== "all"
                                    || libraryView.offlineOnlyFilter
                                    || libraryView.pinKindFilter !== "all"
                                    || index < libraryView.allPreviewLimit)
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            TrackRow {
                                id: likedTrackRow
                                objectName: "libraryLikedTrackRow"
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                rowIndex: likedTrackWrapper.index
                                trackNumber: likedTrackWrapper.index + 1
                                title: likedTrackWrapper.title || (likedTrackWrapper.item && likedTrackWrapper.item.title ? String(likedTrackWrapper.item.title) : "")
                                artistName: likedTrackWrapper.artistName || (likedTrackWrapper.item && likedTrackWrapper.item.artist_name ? String(likedTrackWrapper.item.artist_name) : "")
                                albumTitle: likedTrackWrapper.albumTitle || (likedTrackWrapper.item && likedTrackWrapper.item.album_title ? String(likedTrackWrapper.item.album_title) : "")
                                albumMbid: likedTrackWrapper.item && likedTrackWrapper.item.album_mbid ? String(likedTrackWrapper.item.album_mbid) : ""
                                artistMbid: likedTrackWrapper.artistMbid || (likedTrackWrapper.item && likedTrackWrapper.item.artist_mbid ? String(likedTrackWrapper.item.artist_mbid) : "")
                                coverUrl: likedTrackWrapper.coverUrl ? likedTrackWrapper.coverUrl : ""
                                durationMs: Number(likedTrackWrapper.durationMs || (likedTrackWrapper.item && likedTrackWrapper.item.duration_ms ? likedTrackWrapper.item.duration_ms : 0))
                                durationText: likedTrackWrapper.durationText ? String(likedTrackWrapper.durationText) : ""
                                availabilityTier: likedTrackWrapper.availabilityTier ? String(likedTrackWrapper.availabilityTier) : "unknown"
                                showCover: true
                                showAlbum: true
                                keyboardFocused: libraryLikedList.keyboardActive && libraryLikedList.currentIndex === likedTrackWrapper.index
                                selected: libraryLikedList.currentIndex === likedTrackWrapper.index
                                isLiked: true
                                isPinned: libraryView.isTrackPinned(likedTrackWrapper.item)
                                localState: libraryView.localStateFor(likedTrackWrapper.item)
                                recordingMbid: likedTrackWrapper.item && likedTrackWrapper.item.recording_mbid
                                    ? String(likedTrackWrapper.item.recording_mbid) : ""
                                trackKey: libraryView.canonicalTrackKey(likedTrackWrapper.item)
                                onPlayRequested: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), likedTrackWrapper.index, false)
                                onClicked: {
                                    libraryLikedList.focusIndex(likedTrackWrapper.index)
                                    libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), likedTrackWrapper.index, false)
                                }
                                onArtistClicked: if (likedTrackRow.artistMbid.length > 0) libraryView.openArtist(likedTrackRow.artistMbid, null)
                                onLikeToggled: libraryView.toggleLikeTrack(likedTrackWrapper.item)
                                onPlayNextRequested: libraryView.playNextTrack(likedTrackWrapper.item)
                                onAddToQueueRequested: libraryView.addToQueueTrack(likedTrackWrapper.item)
                                onChooseStreamSourceRequested: libraryView.chooseStreamSourceRequested(likedTrackWrapper.item)
                                onAddToPlaylistRequested: libraryView.addToPlaylistRequested(likedTrackWrapper.item)
                                onPinOfflineRequested: libraryView.pinOfflineRequested("track", libraryView.canonicalTrackKey(likedTrackWrapper.item), [likedTrackWrapper.item])
                                onUnpinOfflineRequested: libraryView.unpinOfflineRequested("", "", libraryView.canonicalTrackKey(likedTrackWrapper.item))
                                onStartRadioRequested: libraryView.startRadioFromTrack(likedTrackWrapper.item)
                                onOpenAlbumRequested: function(mbid, hint) { if (mbid.length > 0) libraryView.openAlbum(mbid, hint) }
                                onOpenArtistRequested: function(mbid, hint) { if (mbid.length > 0) libraryView.openArtist(mbid, hint) }
                            }

                            // Pin-kind badge (UI Milestone 27): Downloaded / Auto-cache / Prefetch.
                            Rectangle {
                                id: likedPinKindBadge
                                objectName: "libraryPinKindBadge"
                                property bool hintStateBearing: true
                                readonly property string pinKindName: libraryView.pinKindLabel(libraryView.pinKindOf(likedTrackWrapper.item))
                                readonly property string stateHint: qsTr("Offline copy saved as %1 by peerpolisd; a deliberate download or removal changes this kind.").arg(pinKindName)
                                readonly property string stateName: qsTr("%1 offline copy").arg(pinKindName)
                                visible: libraryView.pinKindLabel(libraryView.pinKindOf(likedTrackWrapper.item)).length > 0
                                    && libraryView.availableWidth >= 560
                                Layout.alignment: Qt.AlignVCenter
                                implicitHeight: 20
                                implicitWidth: likedPinKindLbl.implicitWidth + 12
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.accent, 0.18)
                                border.color: Theme.accent
                                border.width: 1
                                Accessible.role: Accessible.StaticText
                                Accessible.name: likedPinKindBadge.stateName
                                Accessible.description: likedPinKindBadge.stateHint
                                Label {
                                    id: likedPinKindLbl
                                    anchors.centerIn: parent
                                    text: libraryView.pinKindLabel(libraryView.pinKindOf(likedTrackWrapper.item))
                                    color: Theme.accent
                                    font.pixelSize: 9
                                    font.bold: true
                                    Accessible.ignored: true
                                }
                                HoverToolTip {
                                    text: likedPinKindBadge.stateHint
                                    tooltipEnabled: likedPinKindBadge.visible
                                }
                            }

                            // Storage provenance badge (UI Milestone 27.2): visible when mirrored locally.
                            Rectangle {
                                id: likedProvenanceBadge
                                objectName: "libraryTrackProvenanceBadge"
                                property bool hintStateBearing: true
                                readonly property string provKey: libraryView.pinProvenanceOf(likedTrackWrapper.item)
                                readonly property string stateName: libraryView.pinProvenanceLabel(provKey)
                                readonly property string stateHint: libraryView.pinProvenanceHint(provKey)
                                visible: provKey === "mirror" && libraryView.availableWidth >= 560
                                Layout.alignment: Qt.AlignVCenter
                                implicitHeight: 20
                                implicitWidth: likedProvLbl.implicitWidth + 12
                                radius: Theme.radiusPill
                                color: Theme.bgElevated
                                border.color: Theme.borderSubtle
                                border.width: 1
                                Accessible.role: Accessible.StaticText
                                Accessible.name: likedProvenanceBadge.stateName
                                Accessible.description: likedProvenanceBadge.stateHint
                                Label {
                                    id: likedProvLbl
                                    anchors.centerIn: parent
                                    text: likedProvenanceBadge.stateName
                                    color: Theme.textSecondary
                                    font.pixelSize: 9
                                    font.bold: true
                                    Accessible.ignored: true
                                }
                                HoverToolTip {
                                    text: likedProvenanceBadge.stateHint
                                    tooltipEnabled: likedProvenanceBadge.visible
                                }
                            }
                        }
                    }
                }
            }

            // SECTION 2: Custom Playlists
            LibrarySectionCard {
                id: playlistsSectionCard
                visible: libraryView.activeTab === "all" || libraryView.activeTab === "playlists"
                sectionKey: "playlists"
                title: qsTr("Playlists")
                itemCount: playlistsModel.count
                previewLimit: libraryView.allPreviewLimit
                emptyText: qsTr("Create your first playlist using '+ New Playlist' above.")
                collapsed: libraryView.isSectionCollapsed("playlists")
                collapsible: libraryView.activeTab === "all"
                showViewAll: libraryView.activeTab === "all"
                onToggleCollapsed: libraryView.toggleSectionCollapsed("playlists")
                onViewAllClicked: libraryView.activeTab = "playlists"

                ColumnLayout {
                    visible: libraryView.folderRows.length > 0
                    Layout.fillWidth: true
                    spacing: 2

                    Repeater {
                        objectName: "folderRowsRepeater"
                        model: folderRowsModel

                        delegate: Item {
                            id: folderRowItem
                            required property int index
                            required property var item
                            Layout.fillWidth: true
                            implicitHeight: item.kind === "folder" ? 34 : 38
                            visible: libraryView.activeTab !== "all" || index < libraryView.allPreviewLimit

                            RowLayout {
                                anchors.fill: parent
                                anchors.leftMargin: item.depth * 16
                                visible: item.kind === "folder"
                                spacing: 4

                                Button {
                                    objectName: "libraryFolderToggle_" + item.id
                                    Component.onCompleted: objectName = "libraryFolderToggle_" + item.id
                                    implicitWidth: 22
                                    implicitHeight: 22
                                    Accessible.name: item.expanded
                                        ? qsTr("Collapse folder %1").arg(item.name)
                                        : qsTr("Expand folder %1").arg(item.name)
                                    HoverToolTip {
                                        text: item.expanded ? qsTr("Collapse folder") : qsTr("Expand folder")
                                    }
                                    onClicked: libraryView.toggleFolder(item.id)
                                    background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                    contentItem: Icon { name: item.expanded ? "expand_more" : "chevron_right"; size: Theme.iconXs; color: Theme.textSecondary }
                                }

                                Button {
                                    id: folderNameButton
                                    objectName: "libraryFolderRow_" + item.id
                                    Component.onCompleted: objectName = "libraryFolderRow_" + item.id
                                    Layout.fillWidth: true
                                    text: item.name + " (" + item.count + ")"
                                    Accessible.name: qsTr("Folder %1, %2 playlists, %3")
                                        .arg(item.name)
                                        .arg(item.count)
                                        .arg(item.expanded ? qsTr("expanded") : qsTr("collapsed"))
                                    Accessible.description: qsTr("Playlists are grouped here; your music files never move")
                                    onClicked: libraryView.toggleFolder(item.id)
                                    background: Rectangle {
                                        radius: Theme.radiusSm
                                        color: item.expanded ? Theme.bgElevated : "transparent"
                                        border.color: Theme.borderSubtle
                                    }
                                    contentItem: Label {
                                        text: parent.text
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        leftPadding: Theme.spaceSm
                                        rightPadding: Theme.spaceSm
                                    }

                                    DropArea {
                                        anchors.fill: parent
                                        onDropped: function(drop) {
                                            if (drop.source && drop.source.playlistId) {
                                                drop.accept(Qt.MoveAction)
                                                libraryView.movePlaylistToFolder(drop.source.playlistId, item.id)
                                            }
                                        }
                                    }
                                }

                                ToolButton {
                                    objectName: "libraryFolderMenu_" + item.id
                                    Component.onCompleted: objectName = "libraryFolderMenu_" + item.id
                                    implicitWidth: 22
                                    implicitHeight: 22
                                    Accessible.name: qsTr("Folder actions for %1").arg(item.name)
                                    HoverToolTip { text: qsTr("Folder actions") }
                                    onClicked: {
                                        folderActionsMenu.folderId = item.id
                                        folderActionsMenu.folderName = item.name
                                        folderActionsMenu.popup()
                                    }
                                    contentItem: Icon { name: "more_horiz"; size: Theme.iconXs; color: Theme.textSecondary }
                                }
                            }

                            RowLayout {
                                anchors.fill: parent
                                anchors.leftMargin: item.depth * 16
                                visible: item.kind === "playlist"
                                spacing: 4

                                Button {
                                    id: plPill
                                    objectName: "libraryPlaylistPillButton"
                                    property string playlistId: item.id
                                    Layout.fillWidth: true
                                    leftPadding: Theme.spaceMd
                                    rightPadding: Theme.spaceMd
                                    readonly property bool selected: item.id === libraryView.selectedPlaylistId
                                    text: item.name
                                        + (item.smart ? " · Smart" : " (" + item.trackCount + ")")
                                    Accessible.name: item.smart
                                        ? qsTr("Smart playlist %1, updates automatically, open playlist").arg(item.name)
                                        : qsTr("Playlist %1, %2 tracks, open playlist").arg(item.name).arg(item.trackCount)
                                    Accessible.checkable: true
                                    Accessible.checked: plPill.selected
                                    onClicked: libraryView.loadPlaylistTracks(item.id)
                                    background: Rectangle {
                                        radius: Theme.radiusSm
                                        color: plPill.selected ? Theme.bgHover : Theme.bgElevated
                                        border.color: plPill.selected ? Theme.accent : Theme.borderSubtle
                                    }
                                    contentItem: RowLayout {
                                        spacing: 4
                                        Icon {
                                            name: item.smart ? "star" : "music_note"
                                            size: Theme.iconXs
                                            color: Theme.textSecondary
                                        }
                                        Label {
                                            Layout.fillWidth: true
                                            text: plPill.text
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: plPill.selected
                                            elide: Text.ElideRight
                                        }
                                    }

                                    DragHandler {
                                        id: playlistDrag
                                        target: null
                                        onActiveChanged: {
                                            if (active) {
                                                plPill.Drag.source = plPill
                                                plPill.Drag.hotSpot = Qt.point(plPill.width / 2, plPill.height / 2)
                                                plPill.Drag.active = true
                                            } else {
                                                plPill.Drag.active = false
                                            }
                                        }
                                    }
                                }

                                ToolButton {
                                    objectName: "libraryPlaylistMoveButton_" + item.id
                                    Component.onCompleted: objectName = "libraryPlaylistMoveButton_" + item.id
                                    implicitWidth: 24
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Move playlist %1 to a folder").arg(item.name)
                                    Accessible.description: qsTr("Moves this playlist into another folder")
                                    HoverToolTip { text: qsTr("Move to folder") }
                                    onClicked: {
                                        movePlaylistDialog.playlistId = item.id
                                        movePlaylistDialog.playlistName = item.name
                                        movePlaylistDialog.open()
                                    }
                                    contentItem: Icon { name: "drive_file_move"; size: Theme.iconXs; color: Theme.textMuted }
                                }
                            }
                        }
                    }
                }

                Rectangle {
                    visible: libraryView.selectedPlaylistId.length > 0
                    Layout.fillWidth: true
                    implicitHeight: plHeaderCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle

                    ColumnLayout {
                        id: plHeaderCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        ColumnLayout {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            spacing: 2

                            Label {
                                Layout.fillWidth: true
                                text: libraryView.selectedPlaylistName
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontLg
                                font.bold: true
                                elide: Text.ElideRight
                                maximumLineCount: 1
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: libraryView.selectedPlaylistDesc.length > 0
                                text: libraryView.selectedPlaylistDesc
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                                maximumLineCount: 1
                            }
                        }

                        Flow {
                            id: plHeaderRow
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                        Button {
                            id: libraryPlaylistPlayBtn
                            objectName: "libraryPlaylistPlayButton"
                            leftPadding: 12
                            rightPadding: 12
                            enabled: playlistTracksModel.count > 0
                            Accessible.name: qsTr("Play this playlist")
                            HoverToolTip { text: qsTr("Play the playlist from the first track") }
                            onClicked: libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), 0, false)
                            background: Rectangle { radius: Theme.radiusPill; color: parent.enabled ? Theme.accent : Theme.bgSurface }
                            contentItem: RowLayout {
                                spacing: 4
                                Icon { name: "play_arrow"; size: Theme.iconSm; color: libraryPlaylistPlayBtn.enabled ? Theme.bgCanvas : Theme.textMuted }
                                Label { text: qsTr("Play"); color: libraryPlaylistPlayBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; elide: Text.ElideRight }
                            }
                        }

                        Button {
                            objectName: "libraryPlaylistEditRulesButton"
                            visible: libraryView.selectedPlaylistKind === "smart"
                            text: qsTr("Edit rules")
                            Accessible.name: qsTr("Edit this smart playlist's rules")
                            Accessible.description: qsTr("Changes the rules that decide which tracks match")
                            onClicked: libraryView.openSmartPlaylistEditor()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                            contentItem: Label { text: parent.text; color: Theme.accent; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Button {
                            objectName: "libraryPlaylistSaveAsButton"
                            visible: libraryView.selectedPlaylistKind === "smart"
                            text: qsTr("Save as playlist")
                            Accessible.name: qsTr("Copy this smart playlist into a standard playlist")
                            Accessible.description: qsTr("Creates a snapshot of the matching tracks that you can edit or share")
                            onClicked: libraryView.materializeSelectedSmartPlaylist()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Label {
                            visible: libraryView.selectedPlaylistKind === "smart"
                            text: qsTr("Smart · updates automatically")
                            color: Theme.accent
                            font.pixelSize: 10
                            font.bold: true
                            Accessible.name: qsTr("Smart playlist, updates automatically")
                        }

                        Button {
                            id: offlinePlaylistBtn
                            objectName: "libraryPlaylistOfflineButton"
                            readonly property bool pinned: libraryView.scopeTracksComplete("playlist", libraryView.selectedPlaylistId, playlistTracksModel)
                            readonly property var progress: libraryView.scopeProgress("playlist", libraryView.selectedPlaylistId)
                            enabled: playlistTracksModel.count > 0 && libraryView.selectedPlaylistId.length > 0
                                && !libraryView.scopeActive("playlist", libraryView.selectedPlaylistId)
                            text: progress && progress.progress_text ? progress.progress_text
                                : (pinned ? qsTr("↓ Offline ✓") : qsTr("↓ Offline"))
                            Accessible.name: pinned
                                ? qsTr("Remove this playlist's offline copy")
                                : qsTr("Download this playlist for offline use")
                            Accessible.description: pinned
                                ? qsTr("Deletes the PeerPolis-managed offline files for this playlist")
                                : ""
                            HoverToolTip {
                                text: offlinePlaylistBtn.pinned
                                    ? qsTr("Remove this playlist's offline copy")
                                    : qsTr("Download this playlist for offline use")
                            }
                            onClicked: {
                                if (pinned) {
                                    libraryView.unpinOfflineRequested("playlist", libraryView.selectedPlaylistId, "")
                                } else {
                                    libraryView.pinOfflineRequested("playlist", libraryView.selectedPlaylistId, libraryView.modelToTrackList(playlistTracksModel))
                                }
                            }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: offlinePlaylistBtn.pinned ? Theme.tintColor(Theme.accent, 0.22) : Theme.bgSurface
                                border.color: offlinePlaylistBtn.pinned ? Theme.accent : Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: offlinePlaylistBtn.text
                                color: offlinePlaylistBtn.pinned ? Theme.accent : Theme.textPrimary
                                font.bold: offlinePlaylistBtn.pinned
                                font.pixelSize: Theme.fontXs
                                leftPadding: 10
                                rightPadding: 10
                            }
                        }

                        Button {
                            objectName: "libraryPlaylistRenameButton"
                            text: qsTr("Rename")
                            onClicked: libraryView.openEditPlaylist(libraryView.selectedPlaylistId)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Button {
                            objectName: "libraryPlaylistShareButton"
                            text: qsTr("Share to Group...")
                            enabled: libraryView.hasBridge && coreBridge.daemonConnected && libraryView.selectedPlaylistKind !== "smart"
                            Accessible.name: qsTr("Share this playlist")
                            Accessible.description: libraryView.selectedPlaylistKind === "smart"
                                ? qsTr("Smart playlists update automatically. Save a copy as a playlist, then share it.")
                                : qsTr("Publishes the playlist to the selected PeerPolis group or push channel with its swarm visibility")
                            HoverToolTip {
                                text: libraryView.selectedPlaylistKind === "smart"
                                    ? qsTr("Save a copy as a playlist before sharing")
                                    : qsTr("Share this playlist to a group or push channel")
                            }
                            onClicked: libraryView.openSharePlaylistDialog()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Button {
                            objectName: "libraryPlaylistExportM3uButton"
                            text: qsTr("M3U")
                            Accessible.name: qsTr("Export the playlist as M3U")
                            HoverToolTip { text: qsTr("Export the playlist as an M3U file") }
                            onClicked: if (libraryView.hasBridge) libraryView.reqExportId = coreBridge.callAsyncParams("library.playlists.export", { playlist_id: libraryView.selectedPlaylistId, format: "m3u" })
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Button {
                            objectName: "libraryPlaylistExportJsonButton"
                            text: qsTr("JSON")
                            Accessible.name: qsTr("Export the playlist as JSON")
                            HoverToolTip { text: qsTr("Export the playlist as a JSON file") }
                            onClicked: if (libraryView.hasBridge) libraryView.reqExportId = coreBridge.callAsyncParams("library.playlists.export", { playlist_id: libraryView.selectedPlaylistId, format: "json" })
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Button {
                            objectName: "libraryPlaylistImportButton"
                            text: qsTr("Import…")
                            enabled: libraryView.hasBridge && coreBridge.coreConnected
                            Accessible.name: qsTr("Import a playlist file into this playlist")
                            Accessible.description: qsTr("Choose an M3U, M3U8 or JSON playlist and preview its entries before adding them here")
                            onClicked: libraryView.openImportDialog(libraryView.selectedPlaylistId)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }

                        Button {
                            objectName: "libraryPlaylistDeleteButton"
                            text: qsTr("Delete")
                            Accessible.name: qsTr("Delete this playlist")
                            Accessible.description: qsTr("Deletes the playlist permanently; files on disk are not touched")
                            HoverToolTip { text: qsTr("Delete this playlist permanently") }
                            onClicked: {
                                if (libraryView.hasBridge && libraryView.selectedPlaylistId.length > 0) {
                                    coreBridge.callAsyncParams("library.playlists.delete", { playlist_id: libraryView.selectedPlaylistId })
                                    libraryView.selectedPlaylistId = ""
                                }
                            }
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusError }
                            contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        }
                        }
                    }
                }

                KeyboardList {
                    id: libraryPlaylistList
                    visible: libraryView.selectedPlaylistId.length > 0 && playlistTracksModel.count > 0
                    Layout.fillWidth: true
                    listId: "libraryPlaylist"
                    region: "content"
                    accessibleTitle: libraryView.selectedPlaylistName.length > 0 ? libraryView.selectedPlaylistName : qsTr("Playlist Tracks")
                    flickable: libraryView.contentItem
                    count: playlistTracksModel.count
                    itemAt: function(i) { return playlistTracksModel.get(i) }
                    payloadAt: function(i) {
                        var it = playlistTracksModel.get(i)
                        if (!it) return null
                        return {
                            kind: "track",
                            track: it,
                            trackKey: libraryView.canonicalTrackKey(it),
                            title: it.title ? String(it.title) : "",
                            artist: it.artist_name ? String(it.artist_name) : ""
                        }
                    }
                    onActivated: function(i, it) {
                        libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), i, false)
                    }
                    onMenuRequested: function(i, it, rowItem) {
                        if (rowItem && typeof rowItem.openTrackMenu === "function") {
                            rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                        }
                    }

                    Repeater {
                        model: playlistTracksModel
                        delegate: RowLayout {
                            id: plTrackRow
                            required property int index
                            required property var item
                            required property string title
                            required property string artistName
                            required property string artistMbid
                            required property string albumTitle
                            required property url coverUrl
                            required property string durationText
                            required property string availabilityTier

                            function openTrackMenu(x, y) {
                                plTrackRowItem.openTrackMenu(x, y)
                            }

                            visible: libraryView.rowVisible(plTrackRow.item)
                                && (libraryView.activeTab !== "all"
                                    || libraryView.offlineOnlyFilter
                                    || libraryView.pinKindFilter !== "all"
                                    || plTrackRow.index < libraryView.allPreviewLimit)
                            Layout.fillWidth: true
                            spacing: 4

                            TrackRow {
                                id: plTrackRowItem
                                objectName: "libraryPlaylistTrackRow"
                                Accessible.name: plTrackRow.artistName.length > 0
                                    ? qsTr("Playlist track %1 by %2, play track").arg(plTrackRow.title).arg(plTrackRow.artistName)
                                    : qsTr("Playlist track %1, play track").arg(plTrackRow.title)
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                rowIndex: plTrackRow.index
                                trackNumber: plTrackRow.index + 1
                                title: plTrackRow.title
                                artistName: plTrackRow.artistName
                                albumTitle: plTrackRow.albumTitle
                                coverUrl: plTrackRow.coverUrl
                                durationMs: plTrackRow.item && plTrackRow.item.duration_ms ? Number(plTrackRow.item.duration_ms) : 0
                                durationText: plTrackRow.durationText
                                availabilityTier: plTrackRow.availabilityTier
                                keyboardFocused: libraryPlaylistList.keyboardActive && libraryPlaylistList.currentIndex === plTrackRow.index
                                selected: libraryPlaylistList.currentIndex === plTrackRow.index
                                isLiked: libraryView.isTrackLiked(plTrackRow.item)
                                isPinned: libraryView.isTrackPinned(plTrackRow.item)
                                localState: libraryView.localStateFor(plTrackRow.item)
                                recordingMbid: plTrackRow.item && plTrackRow.item.recording_mbid ? String(plTrackRow.item.recording_mbid) : ""
                                trackKey: libraryView.canonicalTrackKey(plTrackRow.item)
                                onPlayRequested: libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), plTrackRow.index, false)
                                onClicked: {
                                    libraryPlaylistList.focusIndex(plTrackRow.index)
                                    libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), plTrackRow.index, false)
                                }
                                onArtistClicked: if (plTrackRow.artistMbid.length > 0) libraryView.openArtist(plTrackRow.artistMbid, null)
                                onLikeToggled: libraryView.toggleLikeTrack(plTrackRow.item)
                                onPlayNextRequested: libraryView.playNextTrack(plTrackRow.item)
                                onAddToQueueRequested: libraryView.addToQueueTrack(plTrackRow.item)
                                onChooseStreamSourceRequested: libraryView.chooseStreamSourceRequested(plTrackRow.item)
                                onAddToPlaylistRequested: libraryView.addToPlaylistRequested(plTrackRow.item)
                                onPinOfflineRequested: libraryView.pinOfflineRequested("track", libraryView.canonicalTrackKey(plTrackRow.item), [plTrackRow.item])
                                onUnpinOfflineRequested: libraryView.unpinOfflineRequested("", "", libraryView.canonicalTrackKey(plTrackRow.item))
                                onStartRadioRequested: libraryView.startRadioFromTrack(plTrackRow.item)
                                onOpenAlbumRequested: function(mbid, hint) { if (mbid.length > 0) libraryView.openAlbum(mbid, hint) }
                                onOpenArtistRequested: function(mbid, hint) { if (mbid.length > 0) libraryView.openArtist(mbid, hint) }
                            }

                            // Pin-kind badge (UI Milestone 27): Downloaded / Auto-cache / Prefetch.
                            Rectangle {
                                id: playlistPinKindBadge
                                objectName: "libraryPlaylistPinKindBadge"
                                property bool hintStateBearing: true
                                readonly property string pinKindName: libraryView.pinKindLabel(libraryView.pinKindOf(plTrackRow.item))
                                readonly property string stateHint: qsTr("Offline copy saved as %1 by peerpolisd; a deliberate download or removal changes this kind.").arg(pinKindName)
                                readonly property string stateName: qsTr("%1 offline copy").arg(pinKindName)
                                visible: libraryView.pinKindLabel(libraryView.pinKindOf(plTrackRow.item)).length > 0
                                    && libraryView.availableWidth >= 560
                                Layout.alignment: Qt.AlignVCenter
                                implicitHeight: 20
                                implicitWidth: playlistPinKindLbl.implicitWidth + 12
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.accent, 0.18)
                                border.color: Theme.accent
                                border.width: 1
                                Accessible.role: Accessible.StaticText
                                Accessible.name: playlistPinKindBadge.stateName
                                Accessible.description: playlistPinKindBadge.stateHint
                                Label {
                                    id: playlistPinKindLbl
                                    anchors.centerIn: parent
                                    text: libraryView.pinKindLabel(libraryView.pinKindOf(plTrackRow.item))
                                    color: Theme.accent
                                    font.pixelSize: 9
                                    font.bold: true
                                    Accessible.ignored: true
                                }
                                HoverToolTip {
                                    text: playlistPinKindBadge.stateHint
                                    tooltipEnabled: playlistPinKindBadge.visible
                                }
                            }

                            // Storage provenance badge (UI Milestone 27.2): visible when mirrored locally.
                            Rectangle {
                                id: playlistProvenanceBadge
                                objectName: "libraryPlaylistProvenanceBadge"
                                property bool hintStateBearing: true
                                readonly property string provKey: libraryView.pinProvenanceOf(plTrackRow.item)
                                readonly property string stateName: libraryView.pinProvenanceLabel(provKey)
                                readonly property string stateHint: libraryView.pinProvenanceHint(provKey)
                                visible: provKey === "mirror" && libraryView.availableWidth >= 560
                                Layout.alignment: Qt.AlignVCenter
                                implicitHeight: 20
                                implicitWidth: playlistProvLbl.implicitWidth + 12
                                radius: Theme.radiusPill
                                color: Theme.bgElevated
                                border.color: Theme.borderSubtle
                                border.width: 1
                                Accessible.role: Accessible.StaticText
                                Accessible.name: playlistProvenanceBadge.stateName
                                Accessible.description: playlistProvenanceBadge.stateHint
                                Label {
                                    id: playlistProvLbl
                                    anchors.centerIn: parent
                                    text: playlistProvenanceBadge.stateName
                                    color: Theme.textSecondary
                                    font.pixelSize: 9
                                    font.bold: true
                                    Accessible.ignored: true
                                }
                                HoverToolTip {
                                    text: playlistProvenanceBadge.stateHint
                                    tooltipEnabled: playlistProvenanceBadge.visible
                                }
                            }

                            ToolButton {
                                objectName: "libraryPlaylistMoveUpButton"
                                visible: libraryView.selectedPlaylistKind !== "smart"
                                implicitWidth: 26
                                implicitHeight: 26
                                Accessible.name: qsTr("Move track up")
                                enabled: plTrackRow.index > 0
                                HoverToolTip { text: qsTr("Move this track up") }
                                onClicked: if (libraryView.hasBridge) coreBridge.callAsyncParams("library.playlists.reorder", {
                                    playlist_id: libraryView.selectedPlaylistId,
                                    from_index: plTrackRow.index,
                                    to_index: plTrackRow.index - 1
                                })
                                contentItem: Icon { name: "arrow_upward"; size: Theme.iconXs; color: parent.enabled ? Theme.textSecondary : Theme.textMuted }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                            }

                            ToolButton {
                                objectName: "libraryPlaylistMoveDownButton"
                                visible: libraryView.selectedPlaylistKind !== "smart"
                                implicitWidth: 26
                                implicitHeight: 26
                                Accessible.name: qsTr("Move track down")
                                enabled: plTrackRow.index + 1 < playlistTracksModel.count
                                HoverToolTip { text: qsTr("Move this track down") }
                                onClicked: if (libraryView.hasBridge) coreBridge.callAsyncParams("library.playlists.reorder", {
                                    playlist_id: libraryView.selectedPlaylistId,
                                    from_index: plTrackRow.index,
                                    to_index: plTrackRow.index + 1
                                })
                                contentItem: Icon { name: "arrow_downward"; size: Theme.iconXs; color: parent.enabled ? Theme.textSecondary : Theme.textMuted }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                            }

                            ToolButton {
                                objectName: "libraryPlaylistRemoveTrackButton"
                                visible: libraryView.selectedPlaylistKind !== "smart"
                                implicitWidth: 26
                                implicitHeight: 26
                                text: "×"
                                Accessible.name: qsTr("Remove track from playlist")
                                Accessible.description: qsTr("Removes this entry from the playlist; the file on disk is kept")
                                HoverToolTip { text: qsTr("Remove this track from the playlist") }
                                onClicked: if (libraryView.hasBridge) coreBridge.callAsyncParams("library.playlists.removeTrack", {
                                    playlist_id: libraryView.selectedPlaylistId,
                                    entry_id: plTrackRow.item && plTrackRow.item.entry_id ? plTrackRow.item.entry_id : 0,
                                    position: plTrackRow.index
                                })
                                contentItem: Label { text: parent.text; color: Theme.statusError; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                            }
                        }
                    }
                }
            }

            // SECTION 3: Favorite Albums
            LibrarySectionCard {
                id: albumsSectionCard
                visible: libraryView.activeTab === "all" || libraryView.activeTab === "albums"
                sectionKey: "albums"
                title: qsTr("Favorite Albums")
                itemCount: savedAlbumsModel.count
                previewLimit: libraryView.allPreviewLimit
                emptyText: qsTr("No favorite albums yet. Click 'Favorite' on any Album page.")
                filteredEmpty: savedAlbumsModel.count > 0 && libraryView.visibleAlbumCount() === 0
                collapsed: libraryView.isSectionCollapsed("albums")
                collapsible: libraryView.activeTab === "all"
                showViewAll: libraryView.activeTab === "all"
                onToggleCollapsed: libraryView.toggleSectionCollapsed("albums")
                onViewAllClicked: libraryView.activeTab = "albums"

                Flow {
                    objectName: "librarySavedAlbumsGrid"
                    visible: savedAlbumsModel.count > 0 && !albumsSectionCard.filteredEmpty
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    Repeater {
                        model: savedAlbumsModel
                        delegate: MediaCard {
                            objectName: "librarySavedAlbumCard"
                            Accessible.name: artistName.length > 0
                                ? qsTr("Favorite album %1 by %2, open album").arg(title).arg(artistName)
                                : qsTr("Favorite album %1, open album").arg(title)
                            required property int index
                            required property string itemId
                            required title
                            required property string artistName
                            required property string releaseDate
                            required property string releaseType
                            required property url coverUrl
                            required accentHex

                            visible: (!libraryView.offlineOnlyFilter || libraryView.hasScopeTracks("album", itemId))
                                && (libraryView.activeTab !== "all" || libraryView.offlineOnlyFilter || index < libraryView.allPreviewLimit)
                            subtitle: releaseDate.length >= 4 && artistName.length > 0
                                ? releaseDate.slice(0, 4) + " • " + artistName
                                : artistName
                            imageSource: coverUrl
                            badgeText: libraryView.hasScopeTracks("album", itemId) ? qsTr("Offline") : releaseType
                            onClicked: libraryView.openAlbum(itemId, null)
                        }
                    }
                }
            }

            // SECTION 4: Followed Artists
            LibrarySectionCard {
                id: artistsSectionCard
                visible: libraryView.activeTab === "all" || libraryView.activeTab === "artists"
                sectionKey: "artists"
                title: qsTr("Followed Artists")
                itemCount: followedArtistsModel.count
                previewLimit: libraryView.allPreviewLimit
                emptyText: qsTr("No followed artists yet. Click 'Follow' on any Artist page.")
                collapsed: libraryView.isSectionCollapsed("artists")
                collapsible: libraryView.activeTab === "all"
                showViewAll: libraryView.activeTab === "all"
                onToggleCollapsed: libraryView.toggleSectionCollapsed("artists")
                onViewAllClicked: libraryView.activeTab = "artists"

                Flow {
                    objectName: "libraryFollowedArtistsGrid"
                    visible: followedArtistsModel.count > 0
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    Repeater {
                        model: followedArtistsModel
                        delegate: MediaCard {
                            objectName: "libraryFollowedArtistCard"
                            Accessible.name: qsTr("Followed artist %1, open artist").arg(title)
                            required property int index
                            required property string itemId
                            required title
                            required property url coverUrl
                            required accentHex

                            visible: libraryView.activeTab !== "all" || index < libraryView.allPreviewLimit
                            subtitle: qsTr("Artist")
                            imageSource: coverUrl
                            circular: true
                            onClicked: libraryView.openArtist(itemId, null)
                        }
                    }
                }
            }

            // SECTION 5: Available offline (UI Milestone 75).
            // The inventory is a Go projection over pins, auto-cache, prefetch,
            // the local mirror and the connected device's pinned library.
            OfflineInventoryPanel {
                id: offlineInventoryPanel
                Layout.fillWidth: true
                visible: libraryView.activeTab === "offline"
                items: libraryView.offlineInventory
                devices: libraryView.offlineDevices
                selectedDevice: libraryView.offlineSelectedDevice
                summary: libraryView.offlineSummary
                freshness: libraryView.offlineFreshness
                loading: libraryView.offlineLoading
                errorText: libraryView.offlineError
                filteredEmpty: libraryView.offlineSummary !== null
                    && Number(libraryView.offlineSummary.tracks || 0) > 0
                    && libraryView.offlineInventory.length === 0
                onInspectRequested: function(track) { libraryView.inspectTrackFilesRequested(track) }
                onPlayRequested: function(track) { libraryView.playTrack(track) }
                onBrowseRequested: libraryView.activeTab = "albums"
                onSettingsRequested: libraryView.openDownloadSettingsRequested()
                onRetryRequested: libraryView.loadOfflineInventory()
                onDeviceSelected: function(deviceRef) {
                    libraryView.offlineSelectedDevice = String(deviceRef)
                    libraryView.loadOfflineInventory()
                }
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }
}
