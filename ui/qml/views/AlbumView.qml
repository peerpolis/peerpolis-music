import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: albumView

    property string albumMbid: ""
    property bool loading: false
    property string errorMessage: ""
    property string pendingRequestId: ""
    // UI Milestone 96: progressive catalog streaming state.
    property int viewTokenSeq: 0
    property string activeViewToken: ""
    property bool enriching: false

    property string albumTitle: ""
    property string artistMbid: ""
    property string artistName: ""
    property string releaseType: ""
    property string releaseDate: ""
    property string labelName: ""
    property int trackCount: 0
    property double totalDurationMs: 0
    property url coverUrl: ""
    property string coverThumbPath: ""
    property string accentHex: "#1DB954"
    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})
    property var localTrackStates: ({})
    property var pinnedScopes: ({})
    property var pinnedScopeTracks: ({})
    property var offlineScopes: ({})
    property var offlineStarting: ({})
    property bool isSaved: false
    property bool partyModeActive: false
    property bool partyIsHost: false
    // UI Milestone 80: derived hashtags for the album header and its track rows.
    property var hashtags: []
    property var trackHashtags: ({})
    property string pendingHashtagsRequestId: ""

    property bool loaded: false
    property string pendingSaveToggleRequestId: ""
    property var albumWarmup: ({ state: "idle", target_tracks: 0, ready_tracks: 0, resolved_tracks: 0, tier_mix: ({}) })
    property string warmupClientToken: ""
    property string warmupStartRequestId: ""
    property int warmupTokenSeq: 0
    // UI Milestone 22: auto-cache visibility (background stream cache, never an offline copy).
    property var albumCacheStatus: null
    property string cacheStatusRequestId: ""
    property int cacheEventsGeneration: 0
    // UI Milestone 27/27.1: canonical library missing state (SPEC §8 "Moved/missing items").
    // `libraryMissing`/`missingPinnedCount`/`missingPinnedKeys` are shell-owned inputs:
    // the shell binds them to the Go `offline.list.missing_pinned` projection. Never
    // assign them internally (that would remove the shell binding); request a shell
    // refetch instead (`libraryRefreshRequested`).
    property bool libraryMissing: false
    property int missingPinnedCount: 0
    property var missingPinnedKeys: ({})
    property bool libraryLocating: false
    property string libraryScanRequestId: ""
    property int tracklistGeneration: 0
    readonly property bool librarySupported: {
        if (typeof coreBridge === "undefined" || coreBridge === null) return false
        var caps = coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
        return !!(caps.library && caps.library.supported === true)
    }
    readonly property bool canUseHeaderActions: loaded
    readonly property bool canDownloadAlbum: loaded && albumMbid.length > 0 && tracklistModel.count > 0
    readonly property bool isLocalAlbum: albumMbid.length > 0 && albumMbid.indexOf("local:") === 0

    function isTrackMissing(item) {
        if (!item) return false
        return String(item.library_state || "") === "missing" || item.missing === true
    }

    readonly property int libraryMissingTrackCount: {
        var count = 0
        for (var i = 0; i < tracklistModel.count; ++i) {
            if (isTrackMissing(tracklistModel.get(i))) count += 1
        }
        return count
    }

    readonly property bool albumHasMissingPins: {
        // tracklistGeneration keeps this binding live when items change with the same count.
        if (tracklistGeneration < 0) return false
        if (libraryMissing || missingPinnedCount > 0 || libraryMissingTrackCount > 0) return true
        if (missingPinnedKeys) {
            if (albumMbid.length > 0
                    && (missingPinnedKeys[albumMbid] === true || missingPinnedKeys["album:" + albumMbid] === true)) {
                return true
            }
            for (var i = 0; i < tracklistModel.count; ++i) {
                var key = canonicalTrackKey(tracklistModel.get(i))
                if (key.length > 0 && missingPinnedKeys[key] === true) return true
            }
        }
        return false
    }

    readonly property int albumMissingPinCount: Math.max(libraryMissingTrackCount, missingPinnedCount)

    readonly property string albumWarmupState: albumWarmup && albumWarmup.state ? String(albumWarmup.state) : "idle"
    readonly property string albumCacheState: albumCacheStatus && albumCacheStatus.state ? String(albumCacheStatus.state) : ""
    readonly property int albumCacheCompletedTracks: albumCacheStatus && albumCacheStatus.completed_tracks !== undefined
        ? Number(albumCacheStatus.completed_tracks) : 0
    readonly property int albumCacheTotalTracks: albumCacheStatus && albumCacheStatus.total_tracks !== undefined
        ? Number(albumCacheStatus.total_tracks) : 0
    readonly property int albumCachePercent: albumCacheTotalTracks > 0
        ? Math.round(albumCacheCompletedTracks * 100 / albumCacheTotalTracks) : -1
    readonly property string albumCacheOrigin: albumCacheStatus && albumCacheStatus.origin
        ? String(albumCacheStatus.origin) : ""
    readonly property bool albumCacheActive: albumCacheState === "queued" || albumCacheState === "running"
    // §4.4 precedence: auto-cache is only meaningful while nothing is pinned offline; the badge
    // component hides done/canceled states itself, this gate hides it for local/pinned albums.
    readonly property bool albumCacheBadgeVisible: albumMbid.length > 0 && !isLocalAlbum && !isAlbumPinned
        && (albumCacheState === "queued" || albumCacheState === "running" || albumCacheState === "error")
    // §4.4: warmup is suppressed while an auto-cache job is queued/running (Go rejects it with
    // reason "album_cache") and never shown for local-tag-only albums.
    readonly property bool showWarmupPill: {
        if (isLocalAlbum || albumCacheActive) return false
        if (albumWarmupState === "warming") return Number(albumWarmup.target_tracks || 0) > 0
        return albumWarmupState === "ready" || albumWarmupState === "partial" || albumWarmupState === "failed"
    }

    function focusTracks() {
        return albumTracksList.focusFirst()
    }

    signal openArtist(string mbid, var hint)
    signal openHashtag(string key)
    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)
    signal startRadioFromTrack(var track)
    signal addToPartyQueueRequested(var track)
    signal playInPartyRequested(var track)
    signal cancelOfflineRequested(string scopeType, string scopeId)
    signal resumeOfflineRequested(string scopeType, string scopeId)
    signal pinAlbumFromSourceRequested(string sessionId, string sourceId, bool fillUnmatched, var tracks, string downloadScope, string deliveryMode)
    signal playNextListRequested(var tracks)
    signal addAllToQueueRequested(var tracks)
    signal startRadioFromArtistRequested(string artistMbid, string artistName)
    // UI Milestone 22: progress lifecycle signals owned by Main.qml (no map mutation here).
    signal dismissOfflineProgressRequested(string scopeType, string scopeId)
    signal openDownloadsRequested()
    signal albumNoticeRequested(string message, string severity)
    // UI M27.1: ask the shell to refetch offline.list after a library scan.
    signal libraryRefreshRequested()

    function albumMenuContext() {
        return {
            mbid: albumView.albumMbid,
            title: albumView.albumTitle,
            artistName: albumView.artistName,
            artistMbid: albumView.artistMbid,
            trackCount: tracklistModel.count,
            loading: albumView.loading,
            loaded: albumView.loaded,
            isPinned: albumView.isAlbumPinned,
            offlineActive: albumView.offlineActive,
            offlinePaused: albumView.offlinePaused
        }
    }

    function openAlbumMenu(anchor, x, y) {
        albumMenu.openFor(anchor, MenuActions.album(albumMenuContext()), x, y)
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = item.recording_mbid ? item.recording_mbid : (item.track_key ? item.track_key : "")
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

    readonly property string albumScopeKey: albumMbid.length > 0 ? ("album:" + albumMbid) : ""
    // UI Milestone 22 (§4.2 run freshness): a stored snapshot only wins once its updated_at_ms is
    // strictly newer than the optimistic entry's started_at_ms, so a stale terminal snapshot can
    // never shadow a re-download and the first new event always takes over.
    function reconcileProgressSnapshot(snapshot) {
        if (!snapshot) return null
        if (snapshot.scope_state === "done" || snapshot.scope_state === "canceled") return snapshot

        var rawTracks = snapshot.tracks !== undefined && snapshot.tracks !== null ? snapshot.tracks : []
        var total = Number(snapshot.total_tracks || rawTracks.length || 0)
        var changed = false
        var reconciledTracks = []
        var completed = 0
        var failed = 0
        var canceled = 0

        for (var i = 0; i < rawTracks.length; ++i) {
            var tr = rawTracks[i]
            if (!tr) continue
            var st = String(tr.status || "")
            var ph = String(tr.phase || "")
            var isDone = (st === "pinned" || ph === "pinned" || ph === "skipped_pinned")
            if (!isDone) {
                var tk = tr.track_key ? String(tr.track_key) : ""
                var probe = {
                    track_key: tk,
                    recording_mbid: (tk.length > 0 && tk.indexOf("track:") !== 0) ? tk : "",
                    title: tr.title ? String(tr.title) : "",
                    artist_name: albumView.artistName || ""
                }
                if (albumView.isTrackPinned(probe) || albumView.localStateFor(probe) === "downloaded") {
                    isDone = true
                    changed = true
                    var promoted = Object.assign({}, tr)
                    promoted.status = "pinned"
                    promoted.phase = "pinned"
                    promoted.percent = 100
                    promoted.error_code = ""
                    promoted.error_text = ""
                    reconciledTracks.push(promoted)
                    completed += 1
                    continue
                }
            }
            if (isDone) {
                completed += 1
            } else if (st === "error" || ph === "failed") {
                if (ph === "canceled") canceled += 1
                else failed += 1
            }
            reconciledTracks.push(tr)
        }

        var downloadedInAlbum = 0
        for (var j = 0; j < tracklistModel.count; ++j) {
            var item = tracklistModel.get(j)
            if (!item) continue
            if (albumView.isTrackPinned(item) || albumView.localStateFor(item) === "downloaded") {
                downloadedInAlbum += 1
            }
        }
        var snapCompleted = Number(snapshot.completed_tracks || 0)
        var bestCompleted = Math.max(snapCompleted, completed, downloadedInAlbum)
        if (total > 0 && bestCompleted > total) bestCompleted = total
        if (bestCompleted > snapCompleted) changed = true
        if (!changed) return snapshot

        var sum = bestCompleted * 100
        for (var k = 0; k < reconciledTracks.length; ++k) {
            var rtr = reconciledTracks[k]
            if (!rtr) continue
            var rst = String(rtr.status || "")
            var rph = String(rtr.phase || "")
            var rDone = (rst === "pinned" || rph === "pinned" || rph === "skipped_pinned")
            var rPct = Number(rtr.percent !== undefined ? rtr.percent : -1)
            if (!rDone && rPct >= 0) sum += rPct
        }
        var bestPercent = total > 0 ? Math.min(100, Math.max(Number(snapshot.percent || 0), Math.round(sum / total))) : 0
        var nextState = String(snapshot.scope_state || "")
        if (nextState !== "downloading" && nextState !== "resolving" && nextState !== "starting") {
            if (total > 0 && bestCompleted >= total && failed === 0 && canceled === 0) {
                nextState = "done"
            } else if (bestCompleted > 0 && (failed > 0 || canceled > 0 || bestCompleted < total)) {
                nextState = "partial"
            }
        }
        var out = Object.assign({}, snapshot)
        out.tracks = reconciledTracks
        out.completed_tracks = bestCompleted
        out.failed_tracks = failed
        out.canceled_tracks = canceled
        out.percent = bestPercent
        out.scope_state = nextState
        out.progress_text = total > 0 ? (bestCompleted + "/" + total + " • " + bestPercent + "%") : String(snapshot.progress_text || "")
        return out
    }

    property var offlineProgress: {
        if (albumScopeKey.length === 0) return null
        var optimistic = offlineStarting[albumScopeKey]
        var snapshot = offlineScopes[albumScopeKey]
        if (snapshot !== undefined && (optimistic === undefined
                || Number(snapshot.updated_at_ms || 0) > Number(optimistic.started_at_ms || 0))) {
            return reconcileProgressSnapshot(snapshot)
        }
        if (optimistic !== undefined) return optimistic
        return null
    }
    readonly property bool optimisticStarting: {
        var optimistic = offlineStarting[albumScopeKey]
        if (!optimistic || optimistic.scope_state !== "starting") return false
        var snapshot = offlineScopes[albumScopeKey]
        if (snapshot === undefined) return true
        return Number(snapshot.updated_at_ms || 0) <= Number(optimistic.started_at_ms || 0)
    }
    readonly property bool offlineActive: !!offlineProgress && (offlineProgress.scope_state === "starting"
        || offlineProgress.scope_state === "resolving"
        || offlineProgress.scope_state === "downloading")
    readonly property bool offlinePaused: !!offlineProgress && offlineProgress.scope_state === "paused"
    property bool pendingOpenSources: false
    readonly property bool isAlbumPinned: {
        if (albumMbid.length === 0 || tracklistModel.count === 0) return false
        var keys = pinnedScopeTracks["album:" + albumMbid] || []
        for (var i = 0; i < tracklistModel.count; ++i) {
            var item = tracklistModel.get(i)
            var key = canonicalTrackKey(item)
            if (keys.indexOf(key) < 0 && (item.recording_mbid || "").length > 0
                && keys.indexOf(item.recording_mbid) < 0) return false
        }
        return true
    }
    readonly property string pinButtonText: {
        if (offlineActive) return qsTr("Cancel Download")
        if (offlinePaused) return qsTr("Resume Download")
        if (offlineProgress && offlineProgress.progress_text) return offlineProgress.progress_text
        return isAlbumPinned ? qsTr("↓ Pinned Offline ✓") : qsTr("↓ Download for Offline")
    }
    // UI Milestone 24: the pin action label depends on the download lifecycle, so the
    // hover hint and the accessible name share one state-aware string. The shortcut cap
    // only applies when the action starts a new download (§7.2).
    readonly property string pinActionHint: {
        if (offlineActive) return qsTr("Cancel this album download")
        if (offlinePaused) return qsTr("Resume this album download")
        if (isAlbumPinned) return qsTr("Remove this album's offline copy")
        return qsTr("Download this album for offline listening")
    }
    readonly property bool pinActionHasShortcut: !offlineActive && !offlinePaused && !isAlbumPinned
    // Disabled-reason copy for "Choose Source…" kept within the 80-character hint budget.
    readonly property string chooseSourceHint: {
        if (isLocalAlbum) return qsTr("Local files have no release sources")
        if (isAlbumPinned) return qsTr("Already offline; inspect the source list")
        if (offlineActive) return qsTr("Download running; sources shown for reference")
        if (offlinePaused) return qsTr("Download paused; sources shown for reference")
        if (loading && !loaded) return qsTr("Album details are still loading")
        if (loaded && tracklistModel.count === 0) return qsTr("This album has no tracks to download")
        return qsTr("Pick a release for this album")
    }

    function sourcesDialogOptions() {
        return {
            tracklistLoading: loading,
            localAlbum: isLocalAlbum,
            daemonOnline: typeof coreBridge !== "undefined" && coreBridge !== null
                && coreBridge.daemonConnected === true,
            pinned: isAlbumPinned,
            downloadActive: offlineActive || offlinePaused,
            progress: offlineProgress,
            warmup: albumWarmup,
            cacheStatus: albumCacheStatus
        }
    }

    // §D2: the caller is total — every invocation produces a visible dialog state or an explicit
    // notice; pinned/downloading albums open a read-only reference view instead of hiding provenance.
    function chooseSource() {
        if (albumMbid.length === 0) {
            albumNoticeRequested(qsTr("This album has no identifier to search sources for."), "error")
            return
        }
        if (loading && !loaded) {
            albumNoticeRequested(qsTr("Album details are still loading. Try again in a moment."), "info")
            return
        }
        if (tracklistModel.count === 0) {
            albumNoticeRequested(qsTr("This album has no tracklist to match yet."), "info")
            return
        }
        if (isLocalAlbum) {
            albumNoticeRequested(qsTr("Local files have no release sources."), "info")
            return
        }
        sourcesDialog.openFor(albumMbid, albumTitle, artistName, tracksList(), sourcesDialogOptions())
    }

    // §4.2 item "Source details": active/paused opens inspect_download, a terminal card while the
    // album is still pinned opens inspect_pinned. Other terminal states have no inspect surface.
    function openInspectSources() {
        if (offlineActive || offlinePaused) {
            sourcesDialog.openFor(albumMbid, albumTitle, artistName, tracksList(), sourcesDialogOptions())
            return
        }
        if (isAlbumPinned) {
            var options = sourcesDialogOptions()
            options.downloadActive = false
            options.pinned = true
            sourcesDialog.openFor(albumMbid, albumTitle, artistName, tracksList(), options)
        }
    }

    function requestAlbumCacheStatus() {
        if (!loaded || albumMbid.length === 0 || isLocalAlbum) return
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        cacheEventsGeneration += 1
        cacheStatusRequestId = coreBridge.callAsyncParams("cache.album.status", { album_key: albumMbid })
    }

    function scheduleAlbumCacheRefresh() {
        if (!loaded || albumMbid.length === 0 || isLocalAlbum) return
        cacheStatusDebounce.restart()
    }

    function applyAlbumCacheStatus(data) {
        cacheStatusRequestId = ""
        var items = data && data.items && data.items.length !== undefined ? data.items : []
        var match = null
        for (var i = 0; i < items.length; ++i) {
            var item = items[i]
            if (!item) continue
            if (String(item.album_key || "") === albumMbid) {
                match = item
                break
            }
            if (match === null) match = item
        }
        albumCacheStatus = match
    }

    function trackProgress(item) {
        if (!offlineProgress || !offlineProgress.tracks) return null
        var key = canonicalTrackKey(item)
        var mbid = item && item.recording_mbid ? item.recording_mbid : ""
        for (var i = 0; i < offlineProgress.tracks.length; ++i) {
            var tr = offlineProgress.tracks[i]
            if (tr.track_key === key || (mbid.length > 0 && tr.track_key === mbid)) return tr
        }
        return null
    }

    function trackDownloadStatus(item) {
        var p = trackProgress(item)
        return p ? String(p.phase || p.status || "") : ""
    }

    function trackDownloadPercent(item) {
        var p = trackProgress(item)
        return p && p.percent !== undefined ? Number(p.percent) : -1
    }

    function trackDownloadText(item) {
        var p = trackProgress(item)
        if (!p) return ""
        if (p.error_text) return p.error_text
        return p.track_progress_text ? String(p.track_progress_text) : ""
    }

    function tracksList() {
        var list = []
        for (var i = 0; i < tracklistModel.count; ++i) {
            list.push(tracklistModel.get(i))
        }
        return list
    }

    // UI Milestone 27: a recoverable library copy is never silently re-downloaded.
    function locateInLibrary() {
        if (albumMbid.length === 0 || libraryLocating || !librarySupported) return
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        libraryLocating = true
        libraryScanRequestId = coreBridge.callAsyncParams("library.scan", { dry_run: false })
        if (libraryScanRequestId.length === 0) libraryLocating = false
    }

    function downloadAlbumAgain() {
        if (!canDownloadAlbum || offlineActive || offlinePaused) return
        if (offlineStarting && offlineStarting["album:" + albumMbid] === true) return
        albumView.pinOfflineRequested("album", albumMbid, tracksList())
    }

    function toggleSaveAlbum() {
        if (!loaded || typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected || albumMbid.length === 0) return
        if (pendingSaveToggleRequestId.length > 0) return
        pendingSaveToggleRequestId = coreBridge.callAsyncParams("library.savedAlbums.toggle", {
            release_group_mbid: albumMbid,
            title: albumTitle,
            artist_mbid: artistMbid,
            artist_name: artistName,
            release_type: releaseType,
            release_date: releaseDate,
            cover_thumb_path: coverThumbPath,
            accent_hex: accentHex
        })
    }

    function applyWarmupPayload(payload) {
        if (!payload || payload.client_token !== warmupClientToken) return
        if (payload.album_mbid !== undefined && albumMbid.length > 0 && payload.album_mbid !== albumMbid) return
        albumWarmup = payload
    }

    function startWarmup(tracks, title, artist) {
        if (!loaded || albumMbid.length === 0 || !tracks || tracks.length === 0) return
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        warmupTokenSeq += 1
        warmupClientToken = "w" + warmupTokenSeq
        albumWarmup = { state: "warming", client_token: warmupClientToken, album_mbid: albumMbid, target_tracks: 0, ready_tracks: 0, resolved_tracks: 0, tier_mix: ({}) }
        warmupStartRequestId = coreBridge.callAsyncParams("album.warmup", {
            album_mbid: albumMbid,
            album_title: title ? title : albumTitle,
            artist_name: artist ? artist : artistName,
            album_track_count: tracks.length,
            client_token: warmupClientToken,
            tracks: tracks
        })
    }

    function cancelWarmup() {
        if (warmupClientToken.length === 0) return
        var token = warmupClientToken
        var mbid = albumMbid
        warmupClientToken = ""
        warmupStartRequestId = ""
        albumWarmup = ({ state: "idle", target_tracks: 0, ready_tracks: 0, resolved_tracks: 0, tier_mix: ({}) })
        if (typeof coreBridge !== "undefined" && coreBridge && coreBridge.coreConnected) {
            coreBridge.callAsyncParams("album.warmup.cancel", { album_mbid: mbid, client_token: token })
        }
    }

    function leaveView() {
        cancelWarmup()
        cacheStatusDebounce.stop()
        if (activeViewToken.length > 0 && typeof coreBridge !== "undefined" && coreBridge && coreBridge.coreConnected) {
            coreBridge.callAsyncParams("catalog.cancel", {
                kind: "album",
                view_token: activeViewToken
            })
        }
        activeViewToken = ""
        enriching = false
        // A catalog response that lands after the route changed must not repaint
        // the hidden view or start a warmup for an album the user already left.
        pendingRequestId = ""
        pendingSaveToggleRequestId = ""
        loading = false
    }

    function resetForNavigation(mbid, hint) {
        albumMbid = mbid ? mbid.trim() : ""
        loading = false
        loaded = false
        enriching = false
        errorMessage = ""
        pendingRequestId = ""
        pendingSaveToggleRequestId = ""
        albumTitle = hint && hint.title ? hint.title : ""
        artistName = hint && hint.artist_name ? hint.artist_name : ""
        artistMbid = hint && hint.artist_mbid ? hint.artist_mbid : ""
        releaseType = ""
        releaseDate = ""
        labelName = ""
        trackCount = 0
        totalDurationMs = 0
        coverThumbPath = hint && hint.cover_thumb_path ? hint.cover_thumb_path : ""
        coverUrl = coverThumbPath.length > 0 && coreBridge ? coreBridge.toFileUrl(coverThumbPath) : ""
        accentHex = hint && hint.accent_hex ? hint.accent_hex : "#1DB954"
        pendingOpenSources = hint && hint.open_sources === true
        isSaved = false
        tracklistModel.clear()
        hashtags = []
        trackHashtags = ({})
        pendingHashtagsRequestId = ""
        albumTracksList.reset()
        albumWarmup = ({ state: "idle", target_tracks: 0, ready_tracks: 0, resolved_tracks: 0, tier_mix: ({}) })
        warmupClientToken = ""
        warmupStartRequestId = ""
        albumCacheStatus = null
        cacheStatusRequestId = ""
        cacheEventsGeneration += 1
        libraryLocating = false
        libraryScanRequestId = ""
        tracklistGeneration += 1
        cacheStatusDebounce.stop()
        if (contentItem) {
            contentItem.contentY = 0
            contentItem.contentX = 0
        }
    }

    function applyAlbum(data) {
        albumTitle = data && data.title ? data.title : ""
        artistMbid = data && data.artist_mbid ? data.artist_mbid : ""
        artistName = data && data.artist_name ? data.artist_name : ""
        releaseType = data && data.release_type ? data.release_type : "Album"
        releaseDate = data && data.release_date ? data.release_date : ""
        labelName = data && data.label ? data.label : ""
        trackCount = data && data.track_count ? data.track_count : (data && data.tracks ? data.tracks.length : 0)
        totalDurationMs = data && data.total_duration_ms ? data.total_duration_ms : 0
        if (data && data.accent_hex) accentHex = data.accent_hex
        isSaved = !!(data && data.is_saved)
        var coverPath = data && data.cover_full_path
            ? data.cover_full_path
            : (data && data.cover_thumb_path ? data.cover_thumb_path : "")
        if (coverPath.length === 0) coverPath = coverThumbPath
        coverThumbPath = coverPath
        coverUrl = coverPath.length > 0 && coreBridge ? coreBridge.toFileUrl(coverPath) : ""
        tracklistModel.setItems(data && data.tracks ? data.tracks : [])
        tracklistGeneration += 1
        enriching = !!(data && data.enriching)
        loaded = true
        pendingRequestId = ""
        startWarmup(data && data.tracks ? data.tracks : [], albumTitle, artistName)
        requestAlbumCacheStatus()
        requestHashtags()
        if (pendingOpenSources) {
            pendingOpenSources = false
            var appliedTracks = data && data.tracks ? data.tracks : []
            if (appliedTracks.length === 0) {
                albumNoticeRequested(qsTr("This album has no tracklist yet."), "info")
            } else {
                chooseSource()
            }
        }
    }

    // UI Milestone 80: ask Go for the album's and its visible tracks' tags. The
    // payload's context fields only help Go name an entity it has not seen yet;
    // tag values themselves always come from the local derived index.
    function requestHashtags() {
        hashtags = []
        trackHashtags = ({})
        pendingHashtagsRequestId = ""
        if (albumMbid.length === 0) return
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        var entities = [{
            kind: "album",
            id: albumMbid,
            title: albumTitle,
            artist_mbid: artistMbid,
            artist_name: artistName,
            cover_path: coverThumbPath
        }]
        var seen = ({})
        for (var i = 0; i < tracklistModel.count && entities.length < 32; ++i) {
            var it = tracklistModel.get(i)
            var key = canonicalTrackKey(it)
            if (key.length === 0 || seen[key] === true) continue
            seen[key] = true
            entities.push({
                kind: "track",
                id: key,
                artist_mbid: it.artist_mbid ? String(it.artist_mbid) : artistMbid,
                album_mbid: albumMbid,
                title: it.title ? String(it.title) : "",
                artist_name: it.artist_name ? String(it.artist_name) : artistName,
                album_title: albumTitle,
                duration_ms: Number(it.duration_ms || 0),
                cover_path: it.cover_path ? String(it.cover_path) : coverThumbPath
            })
        }
        pendingHashtagsRequestId = coreBridge.callAsyncParams("library.hashtags.forEntities", {
            entities: entities,
            limit: 6
        })
    }

    function loadAlbum(mbid, hint) {
        cancelWarmup()
        resetForNavigation(mbid, hint)
        if (albumMbid.length === 0) return
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) {
            errorMessage = qsTr("Album details are unavailable while the Go core is disconnected.")
            return
        }
        loading = true
        viewTokenSeq += 1
        activeViewToken = "album-" + viewTokenSeq
        pendingRequestId = coreBridge.callAsyncParams("catalog.album", {
            mbid: albumMbid,
            progressive: true,
            view_token: activeViewToken
        })
    }

    contentWidth: availableWidth
    clip: true

    JsonListModel {
        id: tracklistModel
        objectName: "albumTracklistModel"
    }

    // §4.4/§5.3: cache.album.updated is debounced before re-querying cache.album.status.
    Timer {
        id: cacheStatusDebounce
        objectName: "albumCacheStatusDebounce"
        interval: 250
        repeat: false
        onTriggered: albumView.requestAlbumCacheStatus()
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge !== null) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "library.hashtags.forEntities" && requestId === albumView.pendingHashtagsRequestId) {
                albumView.pendingHashtagsRequestId = ""
                if (ok && data && data.entities) {
                    var albumTags = []
                    var byTrack = ({})
                    for (var h = 0; h < data.entities.length; ++h) {
                        var entity = data.entities[h]
                        if (!entity || !entity.hashtags) continue
                        if (String(entity.kind) === "album") albumTags = entity.hashtags
                        else if (String(entity.kind) === "track") byTrack[String(entity.id)] = entity.hashtags
                    }
                    albumView.hashtags = albumTags
                    albumView.trackHashtags = byTrack
                }
                return
            }
            if (method === "library.scan" && requestId === albumView.libraryScanRequestId) {
                albumView.libraryScanRequestId = ""
                albumView.libraryLocating = false
                if (ok && data) {
                    var reattached = Number(data.reattached || 0)
                    var stillMissing = Number(data.missing || 0)
                    // The shell owns the missing props; never assign to them here
                    // (that would break the shell binding). Ask for a refetch.
                    albumView.libraryRefreshRequested()
                    if (reattached > 0) {
                        albumView.albumNoticeRequested(qsTr("Library scan reattached %1 item(s).").arg(reattached), "info")
                    } else {
                        albumView.albumNoticeRequested(qsTr("No files were reattached; %1 item(s) are still missing.").arg(stillMissing), "info")
                    }
                } else {
                    albumView.albumNoticeRequested(error || qsTr("Library scan failed."), "error")
                }
                return
            }
            if (method === "cache.album.status" && requestId === albumView.cacheStatusRequestId) {
                albumView.applyAlbumCacheStatus(data)
                return
            }
            if (method === "library.savedAlbums.toggle" && requestId === albumView.pendingSaveToggleRequestId) {
                albumView.pendingSaveToggleRequestId = ""
                if (ok) albumView.isSaved = !!(data && data.saved)
                return
            }
            if (method === "album.warmup" && requestId === albumView.warmupStartRequestId) {
                albumView.warmupStartRequestId = ""
                if (!ok || !data || !data.accepted) {
                    if (data && data.client_token && data.client_token !== albumView.warmupClientToken) return
                    var reason = data && data.reason ? String(data.reason) : ""
                    if (albumView.warmupClientToken.length > 0) {
                        albumView.warmupClientToken = ""
                        albumView.albumWarmup = ({ state: "idle", target_tracks: 0, ready_tracks: 0, resolved_tracks: 0, tier_mix: ({}) })
                    }
                    // Auto-cache suppresses warmup: keep the truthful cache badge instead of a pill.
                    // disabled/offline/daemon_disconnected stay idle with no copy (no false "caching").
                    if (reason === "album_cache") albumView.requestAlbumCacheStatus()
                    return
                }
                if (data.client_token !== albumView.warmupClientToken) return
                if (!albumView.albumWarmup || albumView.albumWarmup.target_tracks === 0) {
                    albumView.albumWarmup = data
                }
                return
            }
            if (requestId !== albumView.pendingRequestId || method !== "catalog.album") {
                return
            }
            albumView.loading = false
            if (!ok) {
                albumView.errorMessage = error
                albumView.loaded = false
                albumView.pendingRequestId = ""
                return
            }
            albumView.applyAlbum(data)
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "catalog.album.patch") {
                var patch = null
                try { patch = JSON.parse(payloadJson) } catch (e) { return }
                if (!patch) return
                if (albumView.albumMbid.length === 0) return
                var patchMbid = String(patch.mbid || "")
                var patchRg = String(patch.release_group_mbid || "")
                if (patchMbid !== albumView.albumMbid && patchRg !== albumView.albumMbid) return
                if (albumView.activeViewToken.length > 0
                        && String(patch.view_token || "") !== albumView.activeViewToken) return
                var section = String(patch.section || "")
                if (section === "header") {
                    if (patch.title && String(patch.title).length > 0) albumView.albumTitle = String(patch.title)
                    if (patch.artist_name && String(patch.artist_name).length > 0) albumView.artistName = String(patch.artist_name)
                    if (patch.artist_mbid && String(patch.artist_mbid).length > 0) albumView.artistMbid = String(patch.artist_mbid)
                    if (patch.release_type && String(patch.release_type).length > 0) albumView.releaseType = String(patch.release_type)
                    if (patch.release_date !== undefined) albumView.releaseDate = String(patch.release_date || "")
                } else if (section === "cover") {
                    var newFull = patch.cover_full_path ? String(patch.cover_full_path) : ""
                    var newThumb = patch.cover_thumb_path ? String(patch.cover_thumb_path) : ""
                    var newPath = newFull.length > 0 ? newFull : newThumb
                    if (newPath.length > 0) {
                        albumView.coverThumbPath = newPath
                        albumView.coverUrl = coreBridge ? coreBridge.toFileUrl(newPath) : ""
                        for (var ci = 0; ci < tracklistModel.count; ++ci) {
                            var item = tracklistModel.get(ci)
                            if (!item) continue
                            var trackId = albumView.canonicalTrackKey(item)
                            if (trackId.length > 0) {
                                tracklistModel.patchItemById(trackId, { cover_path: newPath })
                            }
                        }
                    }
                    if (patch.accent_hex && String(patch.accent_hex).length > 0) {
                        albumView.accentHex = String(patch.accent_hex)
                    }
                } else if (section === "availability") {
                    var availTracks = patch.tracks && patch.tracks.length !== undefined ? patch.tracks : []
                    for (var ai = 0; ai < availTracks.length; ++ai) {
                        var at = availTracks[ai]
                        if (!at) continue
                        var tier = at.availability_tier ? String(at.availability_tier) : ""
                        if (tier.length === 0) continue
                        var key = at.track_key ? String(at.track_key) : (at.recording_mbid ? String(at.recording_mbid) : "")
                        if (key.length > 0) {
                            tracklistModel.patchItemById(key, { availability_tier: tier })
                        }
                    }
                } else if (section === "done") {
                    albumView.enriching = false
                }
                return
            }
            if (eventType === "album.warmup") {
                var payload = null
                try { payload = JSON.parse(payloadJson) } catch (e) { return }
                if (!payload) return
                albumView.applyWarmupPayload(payload)
                return
            }
            if (eventType === "cache.album.updated") {
                var cacheEvent = null
                try { cacheEvent = JSON.parse(payloadJson) } catch (e) { return }
                if (!cacheEvent) return
                if (albumView.albumMbid.length === 0) return
                if (String(cacheEvent.album_key || "") !== albumView.albumMbid) return
                albumView.scheduleAlbumCacheRefresh()
            }
        }
    }

    ColumnLayout {
        width: albumView.availableWidth
        spacing: Theme.spaceLg

        // Dynamic Gradient Album Header
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: albumHeroGrid.implicitHeight + Theme.spaceLg * 2
            color: Theme.bgElevated

            Rectangle {
                anchors.fill: parent
                gradient: Gradient {
                    GradientStop { position: 0.0; color: Theme.tintColor(albumView.accentHex, 0.55) }
                    GradientStop { position: 1.0; color: Theme.bgSurface }
                }
            }

            GridLayout {
                id: albumHeroGrid
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                columns: albumView.availableWidth < 560 ? 1 : 2
                columnSpacing: Theme.spaceLg
                rowSpacing: Theme.spaceMd

                // High-res Album Cover
                Rectangle {
                    Layout.preferredWidth: 196
                    Layout.preferredHeight: 196
                    Layout.alignment: albumView.availableWidth < 560 ? Qt.AlignHCenter : Qt.AlignVCenter
                    width: 196
                    height: 196
                    radius: Theme.radiusMd
                    color: Theme.tintColor(albumView.accentHex, 0.30)
                    border.color: Theme.borderSubtle
                    border.width: 1
                    clip: true

                    Image {
                        id: coverImg
                        anchors.fill: parent
                        source: albumView.coverUrl
                        fillMode: Image.PreserveAspectCrop
                        visible: status === Image.Ready
                    }

                    Label {
                        anchors.centerIn: parent
                        visible: coverImg.status !== Image.Ready && albumView.albumTitle.length > 0
                        text: albumView.albumTitle.charAt(0).toUpperCase()
                        color: Theme.textPrimary
                        font.pixelSize: 56
                        font.bold: true
                    }

                    Icon {
                        anchors.centerIn: parent
                        visible: coverImg.status !== Image.Ready
                            && albumView.albumTitle.length === 0 && !albumView.loading
                        name: "music_note"
                        size: Theme.iconLg
                        color: Theme.textPrimary
                    }

                    Skeleton {
                        objectName: "albumHeaderSkeleton"
                        anchors.fill: parent
                        visible: albumView.albumMbid.length > 0 && albumView.loading && !albumView.loaded
                        radius: Theme.radiusMd
                    }

                    MouseArea {
                        id: coverMenuArea
                        objectName: "albumCoverMenuArea"
                        anchors.fill: parent
                        acceptedButtons: Qt.LeftButton | Qt.RightButton
                        onPressAndHold: function(mouse) {
                            albumView.openAlbumMenu(coverMenuArea, mouse.x, mouse.y)
                        }
                        onClicked: function(mouse) {
                            if (mouse.button === Qt.RightButton) {
                                albumView.openAlbumMenu(coverMenuArea, mouse.x, mouse.y)
                            }
                        }
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    Layout.alignment: Qt.AlignBottom
                    spacing: Theme.spaceXs

                    Label {
                        text: albumView.releaseType.toUpperCase()
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }

                    Label {
                        Layout.fillWidth: true
                        visible: albumView.albumTitle.length > 0 || (!albumView.loading && albumView.albumMbid.length === 0)
                        text: albumView.albumTitle.length > 0 ? albumView.albumTitle : qsTr("Select an Album")
                        color: Theme.textPrimary
                        font.pixelSize: 32
                        font.bold: true
                        elide: Text.ElideRight
                        maximumLineCount: 2
                        wrapMode: Text.Wrap
                    }

                    Skeleton {
                        objectName: "albumTitleSkeleton"
                        Layout.fillWidth: true
                        Layout.preferredHeight: 34
                        Layout.maximumWidth: 420
                        variant: "text"
                        visible: albumView.albumMbid.length > 0 && albumView.loading && !albumView.loaded
                    }

                    Flow {
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        spacing: Theme.spaceSm

                        Label {
                            visible: albumView.artistName.length > 0
                            width: Math.min(implicitWidth, parent ? parent.width : implicitWidth)
                            text: albumView.artistName
                            color: artistLinkArea.containsMouse ? Theme.accentHover : Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                            font.underline: artistLinkArea.containsMouse
                            elide: Text.ElideRight
                            maximumLineCount: 1
                            Accessible.role: Accessible.Link
                            Accessible.name: qsTr("Open artist %1").arg(albumView.artistName)

                            MouseArea {
                                id: artistLinkArea
                                objectName: "albumArtistLink"
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: Qt.PointingHandCursor
                                onClicked: {
                                    if (albumView.artistMbid.length > 0) {
                                        albumView.openArtist(albumView.artistMbid, { title: albumView.artistName, artist_mbid: albumView.artistMbid })
                                    }
                                }
                            }
                        }

                        Label {
                            visible: albumView.releaseDate.length >= 4
                            text: "• " + albumView.releaseDate.slice(0, 4)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: albumView.trackCount > 0
                            text: "• " + qsTr("%1 tracks").arg(albumView.trackCount)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: albumView.totalDurationMs > 0 && coreBridge
                            text: "• " + (coreBridge ? coreBridge.formatDurationMs(albumView.totalDurationMs) : "")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }
                    }

                    Label {
                        visible: albumView.labelName.length > 0
                        text: qsTr("Label: %1").arg(albumView.labelName)
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    HashtagChipRow {
                        objectName: "albumHashtagRow"
                        Layout.fillWidth: true
                        tags: albumView.hashtags
                        maxVisible: 6
                        onActivated: function(key) { albumView.openHashtag(key) }
                    }

                    Item {
                        Layout.fillWidth: true
                        implicitHeight: 24

                        RowLayout {
                            anchors.fill: parent
                            spacing: Theme.spaceSm

                            WarmupStatePill {
                                objectName: "albumWarmupPill"
                                warmup: albumView.albumWarmup
                                visible: albumView.showWarmupPill
                                Layout.alignment: Qt.AlignVCenter
                            }

                            AlbumCacheBadge {
                                objectName: "albumCacheBadge"
                                state: albumView.albumCacheState
                                completedTracks: albumView.albumCacheCompletedTracks
                                totalTracks: albumView.albumCacheTotalTracks
                                origin: albumView.albumCacheOrigin
                                visible: albumView.albumCacheBadgeVisible
                                Layout.alignment: Qt.AlignVCenter
                            }
                        }
                    }

                    Flow {
                        visible: albumView.albumTitle.length > 0
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        spacing: Theme.spaceSm
                        Layout.topMargin: Theme.spaceXs

                        Button {
                            id: playAlbumBtn
                            objectName: "albumPlayButton"
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            enabled: albumView.canUseHeaderActions && tracklistModel.count > 0
                            Accessible.name: qsTr("Play the album")
                            HoverToolTip { text: qsTr("Play the album from the first track") }
                            onClicked: albumView.playTrackList(albumView.tracksList(), 0, false)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: playAlbumBtn.enabled ? (playAlbumBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                            }
                            contentItem: RowLayout {
                                spacing: 4
                                Icon {
                                    name: "play_arrow"
                                    size: Theme.iconSm
                                    color: playAlbumBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                }
                                Label {
                                    text: qsTr("Play")
                                    color: playAlbumBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                    font.bold: true
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }
                        }

                        Button {
                            id: shuffleAlbumBtn
                            objectName: "albumShuffleButton"
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            enabled: albumView.canUseHeaderActions && tracklistModel.count > 0
                            Accessible.name: qsTr("Shuffle the album")
                            HoverToolTip { text: qsTr("Play the album in shuffled order") }
                            onClicked: albumView.playTrackList(albumView.tracksList(), 0, true)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: shuffleAlbumBtn.hovered ? Theme.bgHover : Theme.bgSurface
                                border.color: Theme.borderSubtle
                            }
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
                            id: saveAlbumBtn
                            objectName: "albumSaveButton"
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            enabled: albumView.canUseHeaderActions
                            text: albumView.isSaved ? qsTr("Favorited") : qsTr("Favorite")
                            Accessible.name: albumView.isSaved
                                ? qsTr("Remove this album from favorites")
                                : qsTr("Add this album to favorites")
                            Accessible.description: albumView.isSaved
                                ? qsTr("Removes the album from favorites; downloaded or shared files stay on disk")
                                : qsTr("Marks this album as a favorite; this does not download it")
                            HoverToolTip {
                                text: albumView.isSaved
                                    ? qsTr("Remove this album from favorites")
                                    : qsTr("Favorite this album (does not download it)")
                            }
                            onClicked: albumView.toggleSaveAlbum()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: albumView.isSaved ? Theme.bgHover : Theme.bgSurface
                                border.color: albumView.isSaved ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                            }
                            contentItem: RowLayout {
                                spacing: 4
                                Icon {
                                    visible: albumView.isSaved
                                    name: "check"
                                    size: Theme.iconXs
                                    color: Theme.accent
                                }
                                Label {
                                    text: saveAlbumBtn.text
                                    color: albumView.isSaved ? Theme.accent : Theme.textPrimary
                                    font.bold: true
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }
                        }

                        Button {
                            id: pinAlbumBtn
                            objectName: "albumPinButton"
                            enabled: albumView.canUseHeaderActions && albumView.albumMbid.length > 0 && tracklistModel.count > 0
                            text: albumView.pinButtonText
                            Accessible.name: albumView.pinActionHint
                            Accessible.description: albumView.isAlbumPinned
                                ? qsTr("Deletes the PeerPolis-managed offline copy from this device")
                                : qsTr("Saves the album files on this device for offline listening")
                            HoverToolTip {
                                text: albumView.pinActionHint
                                shortcut: albumView.pinActionHasShortcut ? Shortcuts.label("downloadAlbum") : ""
                            }
                            onClicked: {
                                if (albumView.offlineActive) {
                                    albumView.cancelOfflineRequested("album", albumView.albumMbid)
                                } else if (albumView.offlinePaused) {
                                    albumView.resumeOfflineRequested("album", albumView.albumMbid)
                                } else if (albumView.isAlbumPinned) {
                                    albumView.unpinOfflineRequested("album", albumView.albumMbid, "")
                                } else {
                                    albumView.pinOfflineRequested("album", albumView.albumMbid, albumView.tracksList())
                                }
                            }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: albumView.isAlbumPinned ? Theme.tintColor(Theme.accent, 0.22) : (pinAlbumBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                                border.color: albumView.isAlbumPinned ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                            }
                            contentItem: Label {
                                text: pinAlbumBtn.text
                                color: albumView.isAlbumPinned ? Theme.accent : Theme.textPrimary
                                font.bold: albumView.isAlbumPinned
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                        }

                        Button {
                            id: albumChooseSourceBtn
                            objectName: "albumChooseSourceButton"
                            text: qsTr("Choose Source…")
                            enabled: albumView.canUseHeaderActions && albumView.albumMbid.length > 0 && tracklistModel.count > 0
                                && !albumView.isLocalAlbum
                            Accessible.name: qsTr("Choose source for this album")
                            Accessible.description: enabled ? "" : albumView.chooseSourceHint
                            HoverToolTip {
                                // D2/D3: every control state explains the outcome, including reference mode.
                                text: albumView.chooseSourceHint
                                tooltipEnabled: true
                            }
                            onClicked: albumView.chooseSource()
                        }

                        ToolButton {
                            id: albumMoreBtn
                            objectName: "albumMenuButton"
                            implicitWidth: 30
                            implicitHeight: 30
                            onClicked: albumView.openAlbumMenu(albumMoreBtn, albumMoreBtn.width, albumMoreBtn.height)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: albumMoreBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: "more_horiz"
                                size: Theme.iconSm
                                color: albumMoreBtn.hovered ? Theme.textPrimary : Theme.textMuted
                            }
                            HoverToolTip {
                                text: qsTr("Album actions")
                            }
                            Accessible.name: qsTr("Album actions")
                        }
                    }

                    Label {
                        objectName: "albumEmptyTracksHint"
                        visible: albumView.loaded && tracklistModel.count === 0
                        Layout.fillWidth: true
                        text: qsTr("No tracks to download for this album.")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    AlbumSourcesDialog {
                        id: sourcesDialog
                        objectName: "albumSourcesDialog"
                        artistMbid: albumView.artistMbid
                        warmup: albumView.albumWarmup
                        cacheStatus: albumView.albumCacheStatus
                        daemonOnline: typeof coreBridge !== "undefined" && coreBridge !== null
                            && coreBridge.daemonConnected === true
                        tracklistLoading: albumView.loading
                        albumPinned: albumView.isAlbumPinned
                        albumDownloadActive: albumView.offlineActive || albumView.offlinePaused
                        onDownloadRequested: function(sessionId, sourceId, fill, scope, deliveryMode) {
                            albumView.pinAlbumFromSourceRequested(sessionId, sourceId, fill, albumView.tracksList(), scope || "current_album", deliveryMode || "auto")
                        }
                        onOpenDownloadsRequested: albumView.openDownloadsRequested()
                    }

                    OfflineDownloadProgress {
                        objectName: "albumOfflineProgress"
                        Layout.fillWidth: true
                        Layout.preferredHeight: implicitHeight
                        scopeKey: albumView.albumScopeKey
                        progress: albumView.offlineProgress
                        starting: albumView.optimisticStarting
                        onCancelRequested: albumView.cancelOfflineRequested("album", albumView.albumMbid)
                        onPauseRequested: {
                            if (coreBridge && coreBridge.coreConnected)
                                coreBridge.callAsyncParams("offline.pause", { scope_type: "album", scope_id: albumView.albumMbid })
                        }
                        onResumeRequested: albumView.resumeOfflineRequested("album", albumView.albumMbid)
                        onRetryRequested: albumView.pinOfflineRequested("album", albumView.albumMbid, albumView.tracksList())
                        onDismissRequested: albumView.dismissOfflineProgressRequested("album", albumView.albumMbid)
                        onSourceDetailsRequested: albumView.openInspectSources()
                        onOpenDownloadsRequested: albumView.openDownloadsRequested()
                    }
                }

            }
        }

        // Error banner
        Label {
            visible: albumView.errorMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            text: albumView.errorMessage
            color: Theme.statusError
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        // Missing-from-library banner (UI Milestone 27). The daemon reports the pinned
        // items as missing; offer a library scan first and an explicit re-download only.
        Rectangle {
            objectName: "albumLibraryMissingBanner"
            visible: albumView.albumHasMissingPins
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: albumMissingCol.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusWarning, 0.16)
            border.color: Theme.statusWarning
            border.width: 1
            Accessible.role: Accessible.Grouping
            Accessible.name: qsTr("Missing from library")
            Accessible.description: albumView.albumMissingPinCount > 0
                ? qsTr("%1 pinned items for this album have no file on disk; locate them in the library before downloading again.")
                    .arg(albumView.albumMissingPinCount)
                : qsTr("Pinned items for this album have no file on disk; locate them in the library before downloading again.")

            ColumnLayout {
                id: albumMissingCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceXs

                Label {
                    objectName: "albumLibraryMissingTitle"
                    Layout.fillWidth: true
                    text: qsTr("Missing from library")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                Label {
                    objectName: "albumLibraryMissingDetail"
                    Layout.fillWidth: true
                    text: albumView.albumMissingPinCount > 0
                        ? qsTr("peerpolisd reports %1 pinned item(s) for this album with no canonical file. Locate them inside the library before downloading anything again.")
                            .arg(albumView.albumMissingPinCount)
                        : qsTr("peerpolisd reports pinned items for this album with no canonical file. Locate them inside the library before downloading anything again.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        id: albumLocateBtn
                        objectName: "albumLocateInLibraryButton"
                        enabled: !albumView.libraryLocating && albumView.librarySupported
                        text: albumView.libraryLocating ? qsTr("Locating…") : qsTr("Locate in library")
                        Accessible.name: qsTr("Locate this album inside the content library")
                        Accessible.description: qsTr("Scan the peerpolisd content library and reattach files that were moved or renamed")
                        HoverToolTip {
                            text: albumView.librarySupported
                                ? qsTr("Scan the library and reattach moved files")
                                : qsTr("Connect peerpolisd with content-library support to scan")
                        }
                        onClicked: albumView.locateInLibrary()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: albumLocateBtn.enabled ? Theme.tintColor(Theme.statusWarning, 0.24) : Theme.bgElevated
                            border.color: albumLocateBtn.enabled ? Theme.statusWarning : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: albumLocateBtn.text
                            color: albumLocateBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.bold: true
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }

                    Button {
                        id: albumDownloadAgainBtn
                        objectName: "albumDownloadAgainButton"
                        enabled: albumView.canDownloadAlbum && !albumView.offlineActive && !albumView.offlinePaused
                            && !(albumView.offlineStarting && albumView.offlineStarting["album:" + albumView.albumMbid] === true)
                        text: qsTr("Download again")
                        Accessible.name: qsTr("Download this album again")
                        Accessible.description: qsTr("Explicitly re-download the album; missing files are never replaced silently")
                        HoverToolTip { text: qsTr("Download the album again") }
                        onClicked: albumView.downloadAlbumAgain()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: albumDownloadAgainBtn.enabled ? Theme.bgSurface : Theme.bgElevated
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: albumDownloadAgainBtn.text
                            color: albumDownloadAgainBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }

                    Item { Layout.fillWidth: true }
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Nothing is re-downloaded automatically while a recoverable library copy may exist.")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }
            }
        }

        // Numbered Tracklist
        ColumnLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: 2

            // Column headers
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceSm
                Layout.rightMargin: Theme.spaceSm
                Layout.bottomMargin: Theme.spaceXs
                spacing: Theme.spaceMd

                Label {
                    Layout.preferredWidth: 28
                    horizontalAlignment: Text.AlignHCenter
                    text: "#"
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("TITLE")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    text: qsTr("SOURCE")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    Layout.preferredWidth: 46
                    horizontalAlignment: Text.AlignRight
                    text: qsTr("TIME")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }
            }

            Rectangle {
                Layout.fillWidth: true
                height: 1
                color: Theme.borderSubtle
                Layout.bottomMargin: Theme.spaceXs
            }

            KeyboardList {
                id: albumTracksList
                Layout.fillWidth: true
                listId: "albumTracks"
                region: "content"
                accessibleTitle: albumView.albumTitle.length > 0 ? qsTr("%1 tracklist").arg(albumView.albumTitle) : qsTr("Album tracklist")
                flickable: albumView.contentItem
                count: tracklistModel.count
                itemAt: function(i) { return tracklistModel.get(i) }
                payloadAt: function(i) {
                    var it = tracklistModel.get(i)
                    if (!it) return null
                    return {
                        kind: "track",
                        track: it,
                        trackKey: albumView.canonicalTrackKey(it),
                        title: it.title ? String(it.title) : "",
                        artist: it.artist_name ? String(it.artist_name) : ""
                    }
                }
                onActivated: function(i, it) {
                    albumView.playTrackList(albumView.tracksList(), i, false)
                }
                onMenuRequested: function(i, it, rowItem) {
                    if (rowItem && typeof rowItem.openTrackMenu === "function") {
                        rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                    }
                }

                Repeater {
                    model: tracklistModel

                    delegate: TrackRow {
                        objectName: "albumTrackRow"
                        Accessible.name: artistName.length > 0
                            ? qsTr("Album track %1 by %2, play track").arg(title).arg(artistName)
                            : qsTr("Album track %1, play track").arg(title)
                        required property int index
                        required property var item
                        required trackNumber
                        required title
                        required artistName
                        required property string artistMbid
                        required durationMs
                        required durationText
                        required availabilityTier

                        Layout.fillWidth: true
                        rowIndex: index
                        showCover: false
                        showAlbum: false
                        keyboardFocused: albumTracksList.keyboardActive && albumTracksList.currentIndex === index
                        selected: albumTracksList.currentIndex === index
                        isLiked: albumView.isTrackLiked(item)
                        isPinned: albumView.isTrackPinned(item)
                        localState: albumView.localStateFor(item)
                        hashtags: albumView.trackHashtags[albumView.canonicalTrackKey(item)] || []
                        showHashtags: true
                        albumMbid: albumView.albumMbid
                        recordingMbid: item && item.recording_mbid ? String(item.recording_mbid) : ""
                        trackKey: albumView.canonicalTrackKey(item)
                        downloadStatus: albumView.trackDownloadStatus(item)
                        downloadPercent: albumView.trackDownloadPercent(item)
                        downloadText: albumView.trackDownloadText(item)
                        partyModeActive: albumView.partyModeActive
                        partyIsHost: albumView.partyIsHost
                        onClicked: {
                            albumTracksList.focusIndex(index)
                            albumView.playTrackList(albumView.tracksList(), index, false)
                        }
                        onPlayRequested: albumView.playTrackList(albumView.tracksList(), index, false)
                        onArtistClicked: {
                            if (artistMbid.length > 0) {
                                albumView.openArtist(artistMbid, { title: albumView.artistName, artist_mbid: artistMbid })
                            }
                        }
                        onLikeToggled: albumView.toggleLikeTrack(item)
                        onPlayNextRequested: albumView.playNextTrack(item)
                        onAddToQueueRequested: albumView.addToQueueTrack(item)
                        onChooseStreamSourceRequested: albumView.chooseStreamSourceRequested(item)
                        onAddToPlaylistRequested: albumView.addToPlaylistRequested(item)
                        onPinOfflineRequested: albumView.pinOfflineRequested("track", albumView.canonicalTrackKey(item), [item])
                        onUnpinOfflineRequested: albumView.unpinOfflineRequested("track", albumView.canonicalTrackKey(item), albumView.canonicalTrackKey(item))
                        onStartRadioRequested: albumView.startRadioFromTrack(item)
                        onHashtagSelected: function(key) { albumView.openHashtag(key) }
                        onAddToPartyQueueRequested: albumView.addToPartyQueueRequested(item)
                        onPlayInPartyRequested: albumView.playInPartyRequested(item)
                    }
                }
            }

            Repeater {
                model: (albumView.loading && !albumView.loaded) ? 6 : 0
                delegate: Item {
                    required property int index
                    objectName: "albumTrackRowSkeleton"
                    visible: albumView.loading && !albumView.loaded
                    Layout.fillWidth: true
                    Layout.preferredHeight: 54
                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: Theme.spaceSm
                        anchors.rightMargin: Theme.spaceSm
                        spacing: Theme.spaceMd
                        Skeleton { Layout.preferredWidth: 24; Layout.preferredHeight: 12; variant: "text" }
                        Skeleton { Layout.fillWidth: true; Layout.preferredHeight: 14; variant: "text" }
                        Skeleton { Layout.preferredWidth: 72; Layout.preferredHeight: 14; variant: "text" }
                    }
                }
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }

    ContextMenuHelper {
        id: albumMenu
        objectName: "contextMenuAlbum"
        onActionTriggered: function(actionId) {
            if (actionId === "album_play_all") {
                albumView.playTrackList(albumView.tracksList(), 0, false)
            } else if (actionId === "album_shuffle") {
                albumView.playTrackList(albumView.tracksList(), 0, true)
            } else if (actionId === "album_play_next") {
                albumView.playNextListRequested(albumView.tracksList())
            } else if (actionId === "album_add_queue") {
                albumView.addAllToQueueRequested(albumView.tracksList())
            } else if (actionId === "album_offline") {
                if (albumView.isAlbumPinned) {
                    albumView.unpinOfflineRequested("album", albumView.albumMbid, "")
                } else {
                    albumView.pinOfflineRequested("album", albumView.albumMbid, albumView.tracksList())
                }
            } else if (actionId === "album_choose_source") {
                albumView.chooseSource()
            } else if (actionId === "album_cancel_download") {
                albumView.cancelOfflineRequested("album", albumView.albumMbid)
            } else if (actionId === "album_resume_download") {
                albumView.resumeOfflineRequested("album", albumView.albumMbid)
            } else if (actionId === "album_radio") {
                albumView.startRadioFromArtistRequested(albumView.artistMbid, albumView.artistName)
            } else if (actionId === "album_go_artist") {
                if (albumView.artistMbid.length > 0) albumView.openArtist(albumView.artistMbid, { title: albumView.artistName, artist_mbid: albumView.artistMbid })
            } else if (actionId === "album_copy_title") {
                albumMenu.copyViaCore("clipboard.album", {
                    album_mbid: albumView.albumMbid,
                    title: albumView.albumTitle,
                    artist_name: albumView.artistName,
                    field: "title"
                }, qsTr("Copied album title."))
            } else if (actionId === "album_copy_mbid") {
                albumMenu.copyViaCore("clipboard.album", {
                    album_mbid: albumView.albumMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            }
        }
    }
}
