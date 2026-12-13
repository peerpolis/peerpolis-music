import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: searchView

    property string query: ""
    property string activeFilter: "all"
    property bool loading: false
    property string errorMessage: ""
    property string pendingRequestId: ""
    property var topResult: null
    property string accentHex: "#1DB954"
    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})
    property var localTrackStates: ({})
    // UI Milestone 80: derived hashtags for the visible track results.
    property var trackHashtags: ({})
    property string pendingHashtagsRequestId: ""

    // UI M30 client-local recent searches. The model is a projection of the Go
    // SQLite store; QML never normalizes, dedupes or caps on its own.
    property bool historyEnabled: true
    property bool historyLoaded: false
    property bool historyStale: true
    property bool historyLoading: false
    property bool historyBusy: false
    property string historyError: ""
    readonly property bool historyUnavailable: !coreBridge || !coreBridge.coreConnected
        || historyError.length > 0
    property int historyGeneration: 0
    property string historyListRequestId: ""
    readonly property int historyCount: searchHistoryModel.count

    // UI Milestone 18 presentation state. Counts come from the applied response
    // slices, never from the models (which are cleared while loading).
    property int trackResultCount: -1
    property int artistResultCount: -1
    property int albumResultCount: -1
    property bool degraded: false
    property var degradedCategories: []
    property var warnings: []

    // QML session snapshot cache keyed by query + normalized filter. Cleared
    // whenever the query changes; bounded to 16 entries.
    property var resultCache: ({})
    property var cacheOrder: []

    readonly property int cacheLimit: 16

    readonly property var filterKeys: ["all", "tracks", "artists", "albums"]
    readonly property var filterOptions: [
        { key: "all", label: qsTr("All") },
        { key: "tracks", label: qsTr("Tracks") },
        { key: "artists", label: qsTr("Artists") },
        { key: "albums", label: qsTr("Albums") }
    ]

    readonly property bool offlineResults: {
        for (var i = 0; i < warnings.length; ++i) {
            var text = String(warnings[i] || "").toLowerCase()
            if (text.indexOf("offline") >= 0) return true
        }
        return false
    }
    readonly property string primaryWarning: warnings.length > 0 ? String(warnings[0]) : ""
    readonly property bool activeBranchDegraded: filterIsDegraded(activeFilter)
    readonly property bool activeBranchOffline: activeBranchDegraded && offlineResults
    readonly property string degradedNoticeText: qsTr("Some metadata sources are unavailable — results may be partial.")
    readonly property string offlineNoticeText: qsTr("Offline: showing local PeerPolis matches only.")
    // Non-degraded informational warning (e.g. symbol-only local limitation).
    readonly property string queryNoticeText: (!activeBranchDegraded && !activeBranchOffline && warnings.length > 0)
        ? primaryWarning
        : ""

    // Cold load (no snapshot for the active tab yet) shows skeletons instead of
    // a blank results canvas.
    readonly property bool showRowsSkeleton: loading
        && tracksModel.count === 0
        && (activeFilter === "all" || activeFilter === "tracks")
    readonly property bool showGridSkeleton: loading
        && ((activeFilter === "artists" && artistsModel.count === 0)
            || (activeFilter === "albums" && albumsModel.count === 0))

    // Per-branch empty state: a sibling slice can never suppress it.
    readonly property bool activeBranchEmptyByCounts: {
        if (activeFilter === "tracks") return trackResultCount === 0
        if (activeFilter === "artists") return artistResultCount === 0
        if (activeFilter === "albums") return albumResultCount === 0
        return topResult === null
            && trackResultCount <= 0
            && artistResultCount <= 0
            && albumResultCount <= 0
    }
    readonly property bool showEmptyState: query.length > 0
        && !loading
        && errorMessage.length === 0
        && activeBranchEmptyByCounts
    readonly property string emptyStateText: {
        if (activeFilter === "tracks") return qsTr("No tracks matched for \"%1\".").arg(query)
        if (activeFilter === "artists") return qsTr("No artists matched for \"%1\".").arg(query)
        if (activeFilter === "albums") return qsTr("No albums matched for \"%1\".").arg(query)
        return qsTr("No catalog matches found for \"%1\".").arg(query)
    }

    signal openArtist(string mbid, var hint)
    signal openHashtag(string key)
    signal openAlbum(string mbid, var hint)

    function resultHint(result) {
        if (!result) return null
        return {
            title: result.name ? result.name : (result.title ? result.title : ""),
            subtitle: result.disambiguation ? result.disambiguation : "",
            artist_name: result.artist_name ? result.artist_name : "",
            artist_mbid: result.artist_mbid ? result.artist_mbid : "",
            cover_thumb_path: result.avatar_local_path ? result.avatar_local_path : (result.cover_thumb_path ? result.cover_thumb_path : ""),
            accent_hex: result.accent_hex ? result.accent_hex : ""
        }
    }
    signal playTrack(var track)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)
    signal startRadioFromTrack(var track)
    signal startRadioFromArtist(string mbid, string name)
    signal playAlbumRequested(string mbid, bool shuffle)
    signal searchQueryReplayed(string query)

    // Card / hero menu target (updated when a card requests its menu).
    property string menuCardKind: ""
    property string menuCardMbid: ""
    property string menuCardTitle: ""

    // UI Milestone 80: ask Go for the tags of the visible track results in one
    // bounded batch. Tags always come from the local index; the extra context
    // only lets Go name a search-only entity it has not indexed yet.
    function requestTrackHashtags() {
        trackHashtags = ({})
        pendingHashtagsRequestId = ""
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        var entities = []
        var seen = ({})
        for (var i = 0; i < tracksModel.count && entities.length < 20; ++i) {
            var it = tracksModel.get(i)
            var key = canonicalTrackKey(it)
            if (key.length === 0 || seen[key] === true) continue
            seen[key] = true
            entities.push({
                kind: "track",
                id: key,
                artist_mbid: it.artist_mbid ? String(it.artist_mbid) : "",
                album_mbid: it.album_mbid ? String(it.album_mbid) : "",
                title: it.title ? String(it.title) : "",
                artist_name: it.artist_name ? String(it.artist_name) : "",
                album_title: it.album_title ? String(it.album_title) : "",
                duration_ms: Number(it.duration_ms || 0),
                cover_path: it.cover_path ? String(it.cover_path) : ""
            })
        }
        if (entities.length === 0) return
        pendingHashtagsRequestId = coreBridge.callAsyncParams("library.hashtags.forEntities", {
            entities: entities,
            limit: 6
        })
    }

    function canonicalTrackKey(item) {
        if (!item) return ""
        if (item.track_key && String(item.track_key).length > 0) return String(item.track_key)
        if (item.recording_mbid && String(item.recording_mbid).length > 0) return String(item.recording_mbid)
        var a = item.artist_name ? String(item.artist_name).toLowerCase().trim() : ""
        var t = item.title ? String(item.title).toLowerCase().trim() : ""
        return "track:" + a + "|" + t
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

    function openHeroMenu(anchor, x, y) {
        if (!searchView.topResult) return
        searchView.menuCardKind = String(searchView.topResult.entity_type || "track")
        searchView.menuCardMbid = String(searchView.topResult.id || "")
        searchView.menuCardTitle = String(searchView.topResult.title || "")
        searchMenu.openFor(anchor, MenuActions.hero({
            entityType: searchView.topResult.entity_type,
            id: searchView.topResult.id,
            title: searchView.topResult.title,
            subtitle: searchView.topResult.subtitle,
            albumMbid: searchView.topResult.album_mbid,
            artistMbid: searchView.topResult.artist_mbid,
            loading: searchView.loading
        }), x, y)
    }

    function openCardMenu(anchor, x, y, kind, itemId, title) {
        searchView.menuCardKind = kind
        searchView.menuCardMbid = itemId
        searchView.menuCardTitle = title
        if (kind === "album") {
            searchMenu.openFor(anchor, MenuActions.albumCard({
                mbid: itemId, title: title, loading: searchView.loading
            }), x, y)
        } else {
            searchMenu.openFor(anchor, MenuActions.artistCard({
                mbid: itemId, name: title, loading: searchView.loading
            }), x, y)
        }
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = item.recording_mbid ? item.recording_mbid : (item.track_key ? item.track_key : "")
        if (key.length > 0 && likedKeys[key] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return likedKeys["track:" + a + "|" + t] === true
    }

    // -----------------------------------------------------------------------
    // M18 filter state machine + session snapshot cache
    // -----------------------------------------------------------------------

    function normalizeFilterKey(filter) {
        if (filter === undefined || filter === null) return "all"
        var key = String(filter).trim().toLowerCase()
        if (key === "" || key === "all" || key === "*") return "all"
        if (key === "track" || key === "tracks" || key === "song" || key === "songs") return "tracks"
        if (key === "artist" || key === "artists") return "artists"
        if (key === "album" || key === "albums") return "albums"
        return "all"
    }

    function cacheKey(q, filterKey) {
        return String(q) + "\u0000" + String(filterKey)
    }

    function countForFilter(filterKey) {
        if (filterKey === "tracks") return trackResultCount
        if (filterKey === "artists") return artistResultCount
        if (filterKey === "albums") return albumResultCount
        if (trackResultCount < 0 || artistResultCount < 0 || albumResultCount < 0) return -1
        return trackResultCount + artistResultCount + albumResultCount
    }

    function countBadgeText(filterKey) {
        var value = countForFilter(filterKey)
        if (value >= 0) return String(value)
        return loading ? "\u2026" : ""
    }

    function countBadgeVisible(filterKey) {
        return countForFilter(filterKey) >= 0 || loading
    }

    function filterIsDegraded(filterKey) {
        if (!degraded) return false
        if (filterKey === "all") return true
        return degradedCategories.indexOf(filterKey) >= 0
    }

    function warningForFilter(filterKey) {
        if (!filterIsDegraded(filterKey)) return ""
        return primaryWarning
    }

    function snapshotCompleteFor(snapshot, category) {
        if (!snapshot) return false
        if (snapshot.filter === "all") {
            if (!snapshot.degraded) return true
            return snapshot.degradedCategories.indexOf(category) < 0
        }
        return snapshot.filter === category && !snapshot.degraded
    }

    function buildSnapshot(data, filterKey) {
        return {
            filter: filterKey,
            topResult: data && data.top_result ? data.top_result : null,
            tracks: data && data.tracks ? data.tracks : [],
            artists: data && data.artists ? data.artists : [],
            albums: data && data.albums ? data.albums : [],
            degraded: !!(data && data.degraded),
            degradedCategories: data && data.degraded_categories ? data.degraded_categories : [],
            warnings: data && data.warnings ? data.warnings : []
        }
    }

    function storeSnapshot(key, snapshot) {
        if (!resultCache) resultCache = ({})
        resultCache[key] = snapshot
        var order = cacheOrder.slice()
        var existing = order.indexOf(key)
        if (existing >= 0) order.splice(existing, 1)
        order.push(key)
        while (order.length > cacheLimit) {
            var dropped = order.shift()
            delete resultCache[dropped]
        }
        cacheOrder = order
    }

    function resetTargetViews(filterKey) {
        if (filterKey === "all") {
            if (searchTracksList) searchTracksList.reset()
            if (searchArtistsGrid) searchArtistsGrid.reset()
            if (searchAlbumsGrid) searchAlbumsGrid.reset()
            if (artistsCarousel) {
                artistsCarousel.currentIndex = -1
                artistsCarousel.contentX = 0
            }
            if (albumsCarousel) {
                albumsCarousel.currentIndex = -1
                albumsCarousel.contentX = 0
            }
        } else if (filterKey === "tracks") {
            if (searchTracksList) searchTracksList.reset()
        } else if (filterKey === "artists") {
            if (searchArtistsGrid) searchArtistsGrid.reset()
        } else if (filterKey === "albums") {
            if (searchAlbumsGrid) searchAlbumsGrid.reset()
        }
    }

    function resetViewsAndScroll() {
        if (searchTracksList) searchTracksList.reset()
        if (searchArtistsGrid) searchArtistsGrid.reset()
        if (searchAlbumsGrid) searchAlbumsGrid.reset()
        if (artistsCarousel) {
            artistsCarousel.currentIndex = -1
            artistsCarousel.contentX = 0
        }
        if (albumsCarousel) {
            albumsCarousel.currentIndex = -1
            albumsCarousel.contentX = 0
        }
        if (contentItem) {
            contentItem.contentY = 0
            contentItem.contentX = 0
        }
    }

    function applySnapshot(snapshot) {
        if (!snapshot) return
        degraded = snapshot.degraded
        degradedCategories = snapshot.degradedCategories ? snapshot.degradedCategories.slice(0) : []
        warnings = snapshot.warnings ? snapshot.warnings.slice(0) : []
        if (snapshot.filter === "all") {
            topResult = snapshot.topResult
            accentHex = snapshot.topResult && snapshot.topResult.accent_hex
                ? snapshot.topResult.accent_hex : "#1DB954"
            tracksModel.setItems(snapshot.tracks)
            artistsModel.setItems(snapshot.artists)
            albumsModel.setItems(snapshot.albums)
            trackResultCount = snapshot.tracks.length
            artistResultCount = snapshot.artists.length
            albumResultCount = snapshot.albums.length
        } else if (snapshot.filter === "tracks") {
            tracksModel.setItems(snapshot.tracks)
            trackResultCount = snapshot.tracks.length
        } else if (snapshot.filter === "artists") {
            artistsModel.setItems(snapshot.artists)
            artistResultCount = snapshot.artists.length
        } else if (snapshot.filter === "albums") {
            albumsModel.setItems(snapshot.albums)
            albumResultCount = snapshot.albums.length
        }
        resetTargetViews(snapshot.filter)
        requestTrackHashtags()
    }

    // Instant, zero-request projection of a cached All snapshot onto a filtered
    // tab (plan section 5.2 step 3).
    function applySnapshotProjection(allSnapshot, category) {
        if (!allSnapshot) return
        degraded = allSnapshot.degraded
        degradedCategories = allSnapshot.degradedCategories ? allSnapshot.degradedCategories.slice(0) : []
        warnings = allSnapshot.warnings ? allSnapshot.warnings.slice(0) : []
        if (category === "tracks") {
            tracksModel.setItems(allSnapshot.tracks)
            trackResultCount = allSnapshot.tracks.length
        } else if (category === "artists") {
            artistsModel.setItems(allSnapshot.artists)
            artistResultCount = allSnapshot.artists.length
        } else if (category === "albums") {
            albumsModel.setItems(allSnapshot.albums)
            albumResultCount = allSnapshot.albums.length
        }
        resetTargetViews(category)
        requestTrackHashtags()
    }

    // Keep the cached All snapshot in lockstep with a filtered response so the
    // All badge/carousel can never disagree with the filtered grid.
    function patchAllSnapshot(category, filteredSnapshot) {
        var allKey = cacheKey(query, "all")
        var allSnapshot = resultCache[allKey]
        if (!allSnapshot) return
        var patched = {
            filter: "all",
            topResult: allSnapshot.topResult,
            tracks: allSnapshot.tracks,
            artists: allSnapshot.artists,
            albums: allSnapshot.albums,
            degraded: allSnapshot.degraded,
            degradedCategories: allSnapshot.degradedCategories ? allSnapshot.degradedCategories.slice(0) : [],
            warnings: allSnapshot.warnings ? allSnapshot.warnings.slice(0) : []
        }
        if (category === "tracks") patched.tracks = filteredSnapshot.tracks
        else if (category === "artists") patched.artists = filteredSnapshot.artists
        else if (category === "albums") patched.albums = filteredSnapshot.albums
        if (!filteredSnapshot.degraded) {
            var remaining = []
            for (var i = 0; i < patched.degradedCategories.length; ++i) {
                if (String(patched.degradedCategories[i]) !== category) {
                    remaining.push(patched.degradedCategories[i])
                }
            }
            patched.degradedCategories = remaining
            patched.degraded = remaining.length > 0
        }
        storeSnapshot(allKey, patched)
    }

    function applyResults(data) {
        var echoedFilter = activeFilter
        if (data && data.filter !== undefined && data.filter !== null) {
            var rawFilter = String(data.filter).trim().toLowerCase()
            var canonical = rawFilter === "all" || rawFilter === "tracks" || rawFilter === "track"
                || rawFilter === "song" || rawFilter === "songs"
                || rawFilter === "artists" || rawFilter === "artist"
                || rawFilter === "albums" || rawFilter === "album"
            if (canonical) {
                echoedFilter = normalizeFilterKey(rawFilter)
                activeFilter = echoedFilter
            }
        }
        var snapshot = buildSnapshot(data, echoedFilter)
        if (echoedFilter !== "all") patchAllSnapshot(echoedFilter, snapshot)
        storeSnapshot(cacheKey(query, echoedFilter), snapshot)

        degraded = snapshot.degraded
        degradedCategories = snapshot.degradedCategories.slice(0)
        warnings = snapshot.warnings.slice(0)

        if (echoedFilter === "all") {
            topResult = snapshot.topResult
            accentHex = snapshot.topResult && snapshot.topResult.accent_hex
                ? snapshot.topResult.accent_hex : "#1DB954"
            tracksModel.setItems(snapshot.tracks)
            artistsModel.setItems(snapshot.artists)
            albumsModel.setItems(snapshot.albums)
            trackResultCount = snapshot.tracks.length
            artistResultCount = snapshot.artists.length
            albumResultCount = snapshot.albums.length
        } else {
            var allSnapshot = resultCache[cacheKey(query, "all")]
            if (echoedFilter === "tracks") {
                tracksModel.setItems(snapshot.tracks)
                trackResultCount = snapshot.tracks.length
                if (!allSnapshot) {
                    artistsModel.clear()
                    albumsModel.clear()
                }
            } else if (echoedFilter === "artists") {
                artistsModel.setItems(snapshot.artists)
                artistResultCount = snapshot.artists.length
                if (!allSnapshot) {
                    tracksModel.clear()
                    albumsModel.clear()
                }
            } else if (echoedFilter === "albums") {
                albumsModel.setItems(snapshot.albums)
                albumResultCount = snapshot.albums.length
                if (!allSnapshot) {
                    tracksModel.clear()
                    artistsModel.clear()
                }
            }
        }
        resetTargetViews(echoedFilter)
        requestTrackHashtags()
        loading = false
        pendingRequestId = ""
    }

    function runSearch(q, filter) {
        var force = arguments.length > 2 && arguments[2] !== undefined ? !!arguments[2] : false
        if (q !== undefined) {
            var trimmedQuery = String(q).trim()
            if (trimmedQuery !== query) {
                query = trimmedQuery
                resultCache = ({})
                cacheOrder = []
                trackResultCount = -1
                artistResultCount = -1
                albumResultCount = -1
                topResult = null
                accentHex = "#1DB954"
                degraded = false
                degradedCategories = []
                warnings = []
                tracksModel.clear()
                artistsModel.clear()
                albumsModel.clear()
            }
        }
        if (filter !== undefined) {
            activeFilter = normalizeFilterKey(filter)
        }
        errorMessage = ""
        resetViewsAndScroll()

        if (query.length === 0) {
            ensureHistoryFresh()
            loading = false
            pendingRequestId = ""
            tracksModel.clear()
            artistsModel.clear()
            albumsModel.clear()
            topResult = null
            trackResultCount = -1
            artistResultCount = -1
            albumResultCount = -1
            degraded = false
            degradedCategories = []
            warnings = []
            return
        }
        if (!coreBridge || !coreBridge.coreConnected) {
            loading = false
            pendingRequestId = ""
            errorMessage = qsTr("Search is unavailable while the Go core is disconnected.")
            return
        }

        var key = cacheKey(query, activeFilter)
        var snapshot = resultCache[key] ? resultCache[key] : null
        if (!force) {
            if (snapshot) {
                // Exact snapshot: instant, zero extra provider request.
                applySnapshot(snapshot)
                loading = false
                pendingRequestId = ""
                return
            }
            if (activeFilter !== "all") {
                var allSnapshot = resultCache[cacheKey(query, "all")]
                if (allSnapshot && snapshotCompleteFor(allSnapshot, activeFilter)) {
                    // Same-query All snapshot projection: instant, zero request.
                    applySnapshotProjection(allSnapshot, activeFilter)
                    loading = false
                    pendingRequestId = ""
                    return
                }
            }
        }

        // Revalidate: keep any displayable snapshot visible while the request is
        // in flight; only a cold key falls through to the skeletons.
        if (snapshot) {
            applySnapshot(snapshot)
        } else if (!force && activeFilter !== "all") {
            var degradedAll = resultCache[cacheKey(query, "all")]
            if (degradedAll) applySnapshotProjection(degradedAll, activeFilter)
        }
        loading = true
        pendingRequestId = coreBridge.callAsyncParams("catalog.search", {
            query: query,
            filter: activeFilter,
            limit: 12
        })
    }

    // C++/harness helper: force a revalidation of (q, filter) without needing a
    // three-argument runSearch() invocation (QML functions must keep the frozen
    // two-parameter meta-object signature used by the M15 tests).
    function runSearchForced(q, filter) {
        runSearch(q, filter, true)
    }

    // C++/harness helper: force-refresh the current query/filter in place.
    function refreshCurrentSearch() {
        runSearch(undefined, undefined, true)
    }

    // --- UI M30 recent searches -------------------------------------------------

    function ensureHistoryFresh() {
        if (!coreBridge || !coreBridge.coreConnected) return
        if (query.length !== 0) return
        if (historyLoading || historyBusy) return
        if (historyLoaded && !historyStale) return
        historyLoading = true
        historyError = ""
        historyListRequestId = coreBridge.callAsyncParams("search.history.list", {})
    }

    function applyHistoryList(data) {
        var items = data && data.entries ? data.entries : []
        searchHistoryModel.setItems(items)
        historyEnabled = data && data.enabled !== undefined ? data.enabled === true : true
        var generation = data && data.generation !== undefined ? Number(data.generation) : 0
        if (generation > historyGeneration) historyGeneration = generation
        historyLoaded = true
        historyStale = false
        historyLoading = false
        historyBusy = false
        historyError = ""
    }

    function recordSearch(q) {
        if (!coreBridge || !coreBridge.coreConnected) return
        var trimmed = String(q === undefined || q === null ? "" : q).trim()
        if (trimmed.length === 0) return
        historyStale = true
        coreBridge.callAsyncParams("search.history.record", {
            query: trimmed,
            generation: historyGeneration
        })
    }

    function recordCurrentSearch() {
        recordSearch(query)
    }

    function replaySearch(entryQuery) {
        var trimmed = String(entryQuery === undefined || entryQuery === null ? "" : entryQuery).trim()
        if (trimmed.length === 0) return
        activeFilter = "all"
        runSearch(trimmed, "all", false)
        recordSearch(trimmed)
        searchQueryReplayed(trimmed)
    }

    function removeHistoryEntry(entryQuery, rowIndex) {
        if (!coreBridge || !coreBridge.coreConnected) return
        var trimmed = String(entryQuery === undefined || entryQuery === null ? "" : entryQuery).trim()
        if (trimmed.length === 0) return
        var items = []
        for (var i = 0; i < searchHistoryModel.count; ++i) {
            var it = searchHistoryModel.get(i)
            if (!it) continue
            if (String(it.query) === trimmed) continue
            items.push({ query: String(it.query) })
        }
        searchHistoryModel.setItems(items)
        historyBusy = true
        historyError = ""
        coreBridge.callAsyncParams("search.history.remove", { query: trimmed })
        if (searchHistoryModel.count > 0) {
            searchHistoryList.focusIndex(Math.max(0, Math.min(rowIndex, searchHistoryModel.count - 1)))
        } else {
            searchHistoryRememberToggle.forceActiveFocus()
        }
    }

    function confirmClearHistory() {
        if (!coreBridge || !coreBridge.coreConnected) return
        historyBusy = true
        historyError = ""
        coreBridge.callAsyncParams("search.history.clear", {})
    }

    function setHistoryEnabled(enabled) {
        if (!coreBridge || !coreBridge.coreConnected) return
        historyBusy = true
        historyError = ""
        coreBridge.callAsyncParams("search.history.setEnabled", { enabled: enabled === true })
    }

    function focusTracks() {
        return searchTracksList.focusFirst()
    }

    // Main.focusPrimaryList() dispatch for the Search view (plan section 6.3).
    function focusPrimaryResult() {
        if (query.length === 0) return searchHistoryList.focusFirst()
        if (activeFilter === "artists") {
            if (artistsModel.count <= 0) return false
            return searchArtistsGrid.focusFirst()
        }
        if (activeFilter === "albums") {
            if (albumsModel.count <= 0) return false
            return searchAlbumsGrid.focusFirst()
        }
        if (searchTracksList.count > 0 && searchTracksList.focusFirst()) return true
        if (activeFilter === "all") {
            if (artistsCarousel.count > 0) {
                artistsCarousel.forceActiveFocus()
                if (artistsCarousel.currentIndex < 0) artistsCarousel.currentIndex = 0
                return true
            }
            if (albumsCarousel.count > 0) {
                albumsCarousel.forceActiveFocus()
                if (albumsCarousel.currentIndex < 0) albumsCarousel.currentIndex = 0
                return true
            }
        }
        return false
    }

    contentWidth: availableWidth
    clip: true

    Component.onCompleted: ensureHistoryFresh()
    onVisibleChanged: {
        if (visible) ensureHistoryFresh()
    }

    JsonListModel { id: tracksModel }
    JsonListModel { id: artistsModel }
    JsonListModel { id: albumsModel }
    JsonListModel { id: searchHistoryModel }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "library.hashtags.forEntities" && requestId === searchView.pendingHashtagsRequestId) {
                searchView.pendingHashtagsRequestId = ""
                if (!ok || !data || !data.entities) return
                var byTrack = ({})
                for (var h = 0; h < data.entities.length; ++h) {
                    var entity = data.entities[h]
                    if (entity && String(entity.kind) === "track" && entity.hashtags) {
                        byTrack[String(entity.id)] = entity.hashtags
                    }
                }
                searchView.trackHashtags = byTrack
                return
            }
            if (requestId !== searchView.pendingRequestId || method !== "catalog.search") {
                return
            }
            searchView.pendingRequestId = ""
            searchView.loading = false
            if (!ok) {
                searchView.errorMessage = error
                return
            }
            searchView.errorMessage = ""
            searchView.applyResults(data)
        }
    }

    Connections {
        target: coreBridge
        function onCoreConnectedChanged() {
            if (coreBridge.coreConnected) searchView.ensureHistoryFresh()
        }
    }

    // UI M30 recent-search command completions. A list only applies to its own
    // request; mutations never clear the model on failure (they re-list instead).
    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "search.history.list") {
                if (requestId !== searchView.historyListRequestId) return
                searchView.historyListRequestId = ""
                if (!ok) {
                    searchView.historyLoading = false
                    searchView.historyError = qsTr("Recent searches are unavailable right now.")
                    return
                }
                searchView.applyHistoryList(data)
                return
            }
            if (method === "search.history.record") {
                if (ok && data && data.generation !== undefined) {
                    var recGen = Number(data.generation)
                    if (recGen > searchView.historyGeneration) searchView.historyGeneration = recGen
                }
                searchView.historyStale = true
                return
            }
            if (method === "search.history.remove") {
                searchView.historyBusy = false
                if (ok) {
                    if (data && data.generation !== undefined) {
                        var remGen = Number(data.generation)
                        if (remGen > searchView.historyGeneration) searchView.historyGeneration = remGen
                    }
                } else {
                    searchView.historyError = qsTr("Recent searches are unavailable right now.")
                    searchView.historyStale = true
                    searchView.ensureHistoryFresh()
                }
                return
            }
            if (method === "search.history.clear") {
                searchView.historyBusy = false
                if (ok) {
                    searchHistoryModel.clear()
                    if (data && data.generation !== undefined) {
                        var clearGen = Number(data.generation)
                        if (clearGen > searchView.historyGeneration) searchView.historyGeneration = clearGen
                    }
                } else {
                    searchView.historyError = qsTr("Recent searches are unavailable right now.")
                    searchView.historyStale = true
                    searchView.ensureHistoryFresh()
                }
                return
            }
            if (method === "search.history.setEnabled") {
                searchView.historyBusy = false
                if (ok && data) {
                    searchView.historyEnabled = data.enabled === true
                    searchHistoryRememberToggle.checked = searchView.historyEnabled
                    if (data.generation !== undefined) {
                        var enGen = Number(data.generation)
                        if (enGen > searchView.historyGeneration) searchView.historyGeneration = enGen
                    }
                    if (searchView.historyEnabled) {
                        searchView.historyStale = true
                        searchView.ensureHistoryFresh()
                    } else {
                        searchHistoryModel.clear()
                        searchView.historyLoaded = true
                        searchView.historyStale = false
                        searchView.historyError = ""
                    }
                } else {
                    searchView.historyError = qsTr("Recent searches are unavailable right now.")
                    searchView.historyStale = true
                    searchView.ensureHistoryFresh()
                }
            }
        }
    }

    ColumnLayout {
        width: searchView.availableWidth
        spacing: Theme.spaceLg

        ArchiveSearchSection {
            query: searchView.query
            onOpenItemRequested: function(identifier) { archiveDialog.openItem(identifier) }
        }

        // Header + Filter Chips
        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceSm

            Label {
                text: searchView.query.length > 0
                    ? qsTr("Results for \"%1\"").arg(searchView.query)
                    : qsTr("Search Catalog")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXl
                font.bold: true
                elide: Text.ElideRight
                Layout.fillWidth: true
            }

            RowLayout {
                spacing: Theme.spaceSm

                Button {
                    id: chip_All
                    objectName: "searchFilterChip_all"
                    readonly property string filterKey: "all"
                    readonly property bool selected: searchView.activeFilter === filterKey
                    readonly property int filterCount: searchView.countForFilter(filterKey)
                    readonly property string filterWarning: searchView.warningForFilter(filterKey)

                    text: qsTr("All")
                    implicitHeight: 32
                    Accessible.name: chip_All.filterCount >= 0
                        ? qsTr("Filter results: %1 (%2)").arg(chip_All.text).arg(chip_All.filterCount)
                        : qsTr("Filter results: %1").arg(chip_All.text)
                    Accessible.checkable: true
                    Accessible.checked: chip_All.selected
                    HoverToolTip {
                        text: chip_All.filterWarning.length > 0 ? chip_All.filterWarning : qsTr("Show tracks, artists, and albums for this search")
                    }
                    onClicked: searchView.runSearch(searchView.query, filterKey)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: chip_All.selected
                            ? Theme.textPrimary
                            : (chip_All.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: chip_All.selected ? Theme.textPrimary : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: RowLayout {
                        spacing: Theme.spaceXs

                        Label {
                            text: chip_All.text
                            color: chip_All.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: chip_All.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceXs
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCount_all"
                            visible: searchView.countBadgeVisible(chip_All.filterKey)
                            text: searchView.countBadgeText(chip_All.filterKey)
                            color: chip_All.selected ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            visible: searchView.loading && chip_All.filterCount >= 0
                            text: "\u2022"
                            color: chip_All.selected ? Theme.bgCanvas : Theme.textMuted
                            font.pixelSize: 10
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCountPartial_all"
                            visible: chip_All.filterWarning.length > 0
                            text: qsTr("partial")
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Item { Layout.preferredWidth: Theme.spaceMd }
                    }
                }

                Button {
                    id: chip_Tracks
                    objectName: "searchFilterChip_tracks"
                    readonly property string filterKey: "tracks"
                    readonly property bool selected: searchView.activeFilter === filterKey
                    readonly property int filterCount: searchView.countForFilter(filterKey)
                    readonly property string filterWarning: searchView.warningForFilter(filterKey)

                    text: qsTr("Tracks")
                    implicitHeight: 32
                    Accessible.name: chip_Tracks.filterCount >= 0
                        ? qsTr("Filter results: %1 (%2)").arg(chip_Tracks.text).arg(chip_Tracks.filterCount)
                        : qsTr("Filter results: %1").arg(chip_Tracks.text)
                    Accessible.checkable: true
                    Accessible.checked: chip_Tracks.selected
                    HoverToolTip {
                        text: chip_Tracks.filterWarning.length > 0 ? chip_Tracks.filterWarning : qsTr("Show only track results for this search")
                    }
                    onClicked: searchView.runSearch(searchView.query, filterKey)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: chip_Tracks.selected
                            ? Theme.textPrimary
                            : (chip_Tracks.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: chip_Tracks.selected ? Theme.textPrimary : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: RowLayout {
                        spacing: Theme.spaceXs

                        Label {
                            text: chip_Tracks.text
                            color: chip_Tracks.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: chip_Tracks.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceXs
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCount_tracks"
                            visible: searchView.countBadgeVisible(chip_Tracks.filterKey)
                            text: searchView.countBadgeText(chip_Tracks.filterKey)
                            color: chip_Tracks.selected ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            visible: searchView.loading && chip_Tracks.filterCount >= 0
                            text: "\u2022"
                            color: chip_Tracks.selected ? Theme.bgCanvas : Theme.textMuted
                            font.pixelSize: 10
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCountPartial_tracks"
                            visible: chip_Tracks.filterWarning.length > 0
                            text: qsTr("partial")
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Item { Layout.preferredWidth: Theme.spaceMd }
                    }
                }

                Button {
                    id: chip_Artists
                    objectName: "searchFilterChip_artists"
                    readonly property string filterKey: "artists"
                    readonly property bool selected: searchView.activeFilter === filterKey
                    readonly property int filterCount: searchView.countForFilter(filterKey)
                    readonly property string filterWarning: searchView.warningForFilter(filterKey)

                    text: qsTr("Artists")
                    implicitHeight: 32
                    Accessible.name: chip_Artists.filterCount >= 0
                        ? qsTr("Filter results: %1 (%2)").arg(chip_Artists.text).arg(chip_Artists.filterCount)
                        : qsTr("Filter results: %1").arg(chip_Artists.text)
                    Accessible.checkable: true
                    Accessible.checked: chip_Artists.selected
                    HoverToolTip {
                        text: chip_Artists.filterWarning.length > 0 ? chip_Artists.filterWarning : qsTr("Show only artist results for this search")
                    }
                    onClicked: searchView.runSearch(searchView.query, filterKey)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: chip_Artists.selected
                            ? Theme.textPrimary
                            : (chip_Artists.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: chip_Artists.selected ? Theme.textPrimary : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: RowLayout {
                        spacing: Theme.spaceXs

                        Label {
                            text: chip_Artists.text
                            color: chip_Artists.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: chip_Artists.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceXs
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCount_artists"
                            visible: searchView.countBadgeVisible(chip_Artists.filterKey)
                            text: searchView.countBadgeText(chip_Artists.filterKey)
                            color: chip_Artists.selected ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            visible: searchView.loading && chip_Artists.filterCount >= 0
                            text: "\u2022"
                            color: chip_Artists.selected ? Theme.bgCanvas : Theme.textMuted
                            font.pixelSize: 10
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCountPartial_artists"
                            visible: chip_Artists.filterWarning.length > 0
                            text: qsTr("partial")
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Item { Layout.preferredWidth: Theme.spaceMd }
                    }
                }

                Button {
                    id: chip_Albums
                    objectName: "searchFilterChip_albums"
                    readonly property string filterKey: "albums"
                    readonly property bool selected: searchView.activeFilter === filterKey
                    readonly property int filterCount: searchView.countForFilter(filterKey)
                    readonly property string filterWarning: searchView.warningForFilter(filterKey)

                    text: qsTr("Albums")
                    implicitHeight: 32
                    Accessible.name: chip_Albums.filterCount >= 0
                        ? qsTr("Filter results: %1 (%2)").arg(chip_Albums.text).arg(chip_Albums.filterCount)
                        : qsTr("Filter results: %1").arg(chip_Albums.text)
                    Accessible.checkable: true
                    Accessible.checked: chip_Albums.selected
                    HoverToolTip {
                        text: chip_Albums.filterWarning.length > 0 ? chip_Albums.filterWarning : qsTr("Show only album results for this search")
                    }
                    onClicked: searchView.runSearch(searchView.query, filterKey)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: chip_Albums.selected
                            ? Theme.textPrimary
                            : (chip_Albums.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: chip_Albums.selected ? Theme.textPrimary : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: RowLayout {
                        spacing: Theme.spaceXs

                        Label {
                            text: chip_Albums.text
                            color: chip_Albums.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: chip_Albums.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceXs
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCount_albums"
                            visible: searchView.countBadgeVisible(chip_Albums.filterKey)
                            text: searchView.countBadgeText(chip_Albums.filterKey)
                            color: chip_Albums.selected ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            visible: searchView.loading && chip_Albums.filterCount >= 0
                            text: "\u2022"
                            color: chip_Albums.selected ? Theme.bgCanvas : Theme.textMuted
                            font.pixelSize: 10
                            verticalAlignment: Text.AlignVCenter
                        }

                        Label {
                            objectName: "searchCountPartial_albums"
                            visible: chip_Albums.filterWarning.length > 0
                            text: qsTr("partial")
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            font.bold: true
                            verticalAlignment: Text.AlignVCenter
                        }

                        Item { Layout.preferredWidth: Theme.spaceMd }
                    }
                }

                Item { Layout.fillWidth: true }

                BusyIndicator {
                    visible: searchView.loading
                    running: searchView.loading
                    implicitWidth: 22
                    implicitHeight: 22
                }
            }
        }

        // Error state
        Rectangle {
            visible: searchView.errorMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: errLbl.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusError, 0.16)
            border.color: Theme.statusError
            border.width: 1

            Label {
                id: errLbl
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                text: searchView.errorMessage
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }
        }

        // UI M30 recent searches (client-local; shown only for an empty query).
        Rectangle {
            id: searchHistorySection
            objectName: "searchHistorySection"
            visible: searchView.query.length === 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: searchHistoryColumn.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: searchHistoryColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        text: qsTr("Recent searches")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontMd
                        font.bold: true
                    }

                    Item { Layout.fillWidth: true }

                    Button {
                        id: searchHistoryClearAllButton
                        objectName: "searchHistoryClearAllButton"
                        visible: searchView.historyEnabled && searchView.historyCount > 0
                        enabled: !searchView.historyBusy
                        text: qsTr("Clear all")
                        Accessible.name: text
                        Accessible.description: qsTr("Permanently deletes all recent searches stored on this device")
                        onClicked: clearHistoryConfirm.open()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: searchHistoryClearAllButton.hovered ? Theme.bgHover : "transparent"
                            border.color: Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: searchHistoryClearAllButton.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: Theme.spaceSm
                            rightPadding: Theme.spaceSm
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                        HoverToolTip {
                            text: qsTr("Deletes every recent search stored on this device; search results and peerpolisd data are unaffected")
                            tooltipEnabled: searchHistoryClearAllButton.visible && searchHistoryClearAllButton.enabled
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: searchView.historyLoading
                    text: qsTr("Loading recent searches…")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    objectName: "searchHistoryErrorLabel"
                    Layout.fillWidth: true
                    visible: searchView.historyUnavailable
                    text: searchView.historyError
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Button {
                    id: searchHistoryRetryButton
                    objectName: "searchHistoryRetryButton"
                    visible: searchView.historyUnavailable
                    enabled: !searchView.historyBusy
                    text: qsTr("Retry")
                    Accessible.name: text
                    onClicked: {
                        searchView.historyError = ""
                        searchView.historyStale = true
                        searchView.ensureHistoryFresh()
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: searchHistoryRetryButton.hovered ? Theme.bgHover : "transparent"
                        border.color: Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: Label {
                        text: searchHistoryRetryButton.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        leftPadding: Theme.spaceSm
                        rightPadding: Theme.spaceSm
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: !searchView.historyEnabled
                    text: qsTr("Recent searches are off. Turning them off deletes the searches stored on this device.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    visible: searchView.historyEnabled && !searchView.historyLoading
                        && searchView.historyCount === 0 && !searchView.historyUnavailable
                    spacing: Theme.spaceXs

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("No recent searches yet. Submit a search and it will appear here.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Find your favorite artists, albums, and tracks")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                        wrapMode: Text.Wrap
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Type in the search bar above — searches are rate-limited and cached locally in SQLite.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }

                Item {
                    id: searchHistoryListContainer
                    objectName: "searchHistoryList"
                    Layout.fillWidth: true
                    visible: searchView.historyEnabled && searchView.historyCount > 0
                    implicitHeight: searchHistoryList.implicitHeight
                    readonly property int count: searchHistoryList.count
                    readonly property int currentIndex: searchHistoryList.currentIndex
                    readonly property var payload: searchHistoryList.payload
                    readonly property bool keyboardActive: searchHistoryList.keyboardActive
                    readonly property string listId: searchHistoryList.listId

                    function focusFirst() { return searchHistoryList.focusFirst() }
                    function focusLast() { return searchHistoryList.focusLast() }
                    function focusIndex(i) { return searchHistoryList.focusIndex(i) }
                    function move(delta) { return searchHistoryList.move(delta) }
                    function reset() { return searchHistoryList.reset() }
                    function reveal(i) { return searchHistoryList.reveal(i) }
                    function delegateItem(i) { return searchHistoryList.delegateItem(i) }
                    function activateCurrent() { return searchHistoryList.activateCurrent() }

                    KeyboardList {
                        id: searchHistoryList
                        anchors.fill: parent
                        listId: "recentSearches"
                        region: "content"
                        accessibleTitle: qsTr("Recent searches")
                        flickable: searchView.contentItem
                        count: searchHistoryModel.count
                        itemAt: function(i) { return searchHistoryModel.get(i) }
                        payloadAt: function(i) {
                            var it = searchHistoryModel.get(i)
                            if (!it) return null
                            return { kind: "recentSearch", query: String(it.query), title: String(it.query) }
                        }
                        onActivated: function(i, it) {
                            if (it && it.query) searchView.replaySearch(it.query)
                        }

                        Repeater {
                            model: searchHistoryModel

                            delegate: Rectangle {
                                id: searchHistoryRow
                                objectName: "searchHistoryRow"
                                required property int index
                                required property var item
                                readonly property string entryQuery: item && item.query !== undefined ? String(item.query) : ""
                                Layout.fillWidth: true
                                implicitHeight: 44
                                radius: Theme.radiusSm
                                color: (searchHistoryMouse.containsMouse
                                    || (searchHistoryList.keyboardActive && searchHistoryList.currentIndex === index))
                                    ? Theme.bgHover : "transparent"
                                Accessible.role: Accessible.ListItem
                                Accessible.name: qsTr("Search again for %1").arg(entryQuery)
                                Accessible.description: qsTr("Runs this search again with all result types")

                                MouseArea {
                                    id: searchHistoryMouse
                                    anchors.fill: parent
                                    anchors.rightMargin: 44
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    onClicked: {
                                        searchHistoryList.focusIndex(index)
                                        searchView.replaySearch(searchHistoryRow.entryQuery)
                                    }
                                }

                                Label {
                                    objectName: "searchHistoryRowLabel"
                                    anchors.left: parent.left
                                    anchors.right: searchHistoryRemoveButton.left
                                    anchors.verticalCenter: parent.verticalCenter
                                    anchors.leftMargin: Theme.spaceSm
                                    anchors.rightMargin: Theme.spaceSm
                                    text: searchHistoryRow.entryQuery
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    elide: Text.ElideRight
                                }

                                ToolButton {
                                    id: searchHistoryRemoveButton
                                    objectName: "searchHistoryRemoveButton"
                                    anchors.right: parent.right
                                    anchors.verticalCenter: parent.verticalCenter
                                    implicitWidth: 36
                                    implicitHeight: 36
                                    enabled: !searchView.historyBusy
                                    text: "×"
                                    Accessible.name: qsTr("Remove %1 from recent searches").arg(searchHistoryRow.entryQuery)
                                    Accessible.description: qsTr("Deletes only this entry from this device")
                                    onClicked: searchView.removeHistoryEntry(searchHistoryRow.entryQuery, searchHistoryRow.index)
                                    contentItem: Label {
                                        text: searchHistoryRemoveButton.text
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontMd
                                        horizontalAlignment: Text.AlignHCenter
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: searchHistoryRemoveButton.hovered ? Theme.bgHover : "transparent"
                                    }
                                    HoverToolTip {
                                        text: qsTr("Removes only this search from this device")
                                    }
                                }
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    CheckBox {
                        id: searchHistoryRememberToggle
                        objectName: "searchHistoryRememberToggle"
                        enabled: !!coreBridge && coreBridge.coreConnected && !searchView.historyBusy
                        text: qsTr("Remember recent searches")
                        checked: searchView.historyEnabled
                        onToggled: searchView.setHistoryEnabled(checked)
                        Accessible.name: text
                        Accessible.description: qsTr("Stores submitted searches only on this device; turning this off deletes the stored searches")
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
                    Layout.fillWidth: true
                    text: qsTr("Stored only on this device. Never sent to peerpolisd, peers, or metadata providers.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        // Degraded / offline metadata notice (per active branch)
        Rectangle {
            id: degradedNotice
            objectName: "searchDegradedNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: searchView.degradedNoticeText
            readonly property string stateName: qsTr("Results may be partial")
            visible: searchView.activeBranchDegraded && !searchView.activeBranchOffline
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: degradedNoticeColumn.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusWarning, 0.16)
            border.color: Theme.statusWarning
            border.width: 1
            Accessible.role: Accessible.StaticText
            Accessible.name: degradedNotice.stateName
            Accessible.description: degradedNotice.stateHint

            ColumnLayout {
                id: degradedNoticeColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceXs

                Label {
                    Layout.fillWidth: true
                    text: searchView.degradedNoticeText
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    visible: searchView.primaryWarning.length > 0
                    text: searchView.primaryWarning
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            HoverToolTip {
                text: degradedNotice.stateHint
                tooltipEnabled: degradedNotice.visible
            }
        }

        // Offline / local-only notice
        Rectangle {
            id: offlineNotice
            objectName: "searchOfflineNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: searchView.offlineNoticeText
            readonly property string stateName: qsTr("Offline results only")
            visible: searchView.activeBranchOffline
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: offlineNoticeColumn.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusWarning, 0.16)
            border.color: Theme.statusWarning
            border.width: 1
            Accessible.role: Accessible.StaticText
            Accessible.name: offlineNotice.stateName
            Accessible.description: offlineNotice.stateHint

            ColumnLayout {
                id: offlineNoticeColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceXs

                Label {
                    Layout.fillWidth: true
                    text: searchView.offlineNoticeText
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    visible: searchView.primaryWarning.length > 0
                    text: searchView.primaryWarning
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            HoverToolTip {
                text: offlineNotice.stateHint
                tooltipEnabled: offlineNotice.visible
            }
        }

        // Non-degraded query notice (e.g. local files cannot match symbol-only names).
        Rectangle {
            id: queryNotice
            objectName: "searchQueryNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: searchView.queryNoticeText
            readonly property string stateName: qsTr("Search limitation")
            visible: searchView.queryNoticeText.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: queryNoticeLabel.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1
            Accessible.role: Accessible.StaticText
            Accessible.name: queryNotice.stateName
            Accessible.description: queryNotice.stateHint

            Label {
                id: queryNoticeLabel
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                text: searchView.queryNoticeText
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            HoverToolTip {
                text: queryNotice.stateHint
                tooltipEnabled: queryNotice.visible
            }
        }

        // Cold-load skeleton for the songs/all branch
        ColumnLayout {
            objectName: "searchSkeletonRows"
            visible: searchView.showRowsSkeleton
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Repeater {
                model: 4

                delegate: RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Skeleton {
                        implicitWidth: 40
                        implicitHeight: 40
                        variant: "circle"
                    }

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs

                        Skeleton {
                            Layout.fillWidth: true
                            Layout.preferredHeight: 14
                            variant: "text"
                        }

                        Skeleton {
                            Layout.preferredWidth: 140
                            Layout.preferredHeight: 12
                            variant: "text"
                        }
                    }
                }
            }
        }

        // Top Result + Songs split row (shared by the All and Tracks branches)
        GridLayout {
            visible: searchView.query.length > 0 && (
                (searchView.activeFilter === "all" && (searchView.topResult !== null || tracksModel.count > 0))
                || (searchView.activeFilter === "tracks" && tracksModel.count > 0))
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            columns: searchView.activeFilter === "tracks" ? 1 : (searchView.availableWidth > 860 ? 2 : 1)
            columnSpacing: Theme.spaceLg
            rowSpacing: Theme.spaceLg

            // Top Result Hero Card (All branch only)
            ColumnLayout {
                visible: searchView.topResult !== null && searchView.activeFilter === "all"
                Layout.fillWidth: true
                Layout.preferredWidth: 320
                Layout.alignment: Qt.AlignTop
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Top Result")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Rectangle {
                    id: heroCard
                    objectName: "searchTopResultCard"
                    Layout.fillWidth: true
                    implicitHeight: 204
                    radius: Theme.radiusMd
                    color: heroMouse.containsMouse ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1
                    Accessible.role: Accessible.ListItem
                    Accessible.name: {
                        if (!searchView.topResult) return qsTr("Top result")
                        var topTitle = String(searchView.topResult.title || searchView.topResult.name || "")
                        var topKind = String(searchView.topResult.entity_type || "track")
                        if (topKind === "artist") return qsTr("Top result artist %1, open artist").arg(topTitle)
                        if (topKind === "album") return qsTr("Top result album %1, open album").arg(topTitle)
                        return qsTr("Top result track %1, open album").arg(topTitle)
                    }
                    HoverToolTip { text: qsTr("Open the top result; right-click for actions") }

                    MouseArea {
                        id: heroMouse
                        objectName: "searchTopResultClickArea"
                        anchors.fill: parent
                        hoverEnabled: true
                        acceptedButtons: Qt.LeftButton | Qt.RightButton
                        cursorShape: Qt.PointingHandCursor
                        property bool longPressFired: false
                        onClicked: function(mouse) {
                            if (mouse.button === Qt.RightButton) {
                                searchView.openHeroMenu(heroMouse, mouse.x, mouse.y)
                                return
                            }
                            if (heroMouse.longPressFired) {
                                heroMouse.longPressFired = false
                                return
                            }
                            if (!searchView.topResult) return
                            if (searchView.topResult.entity_type === "artist") {
                                searchView.openArtist(searchView.topResult.id, resultHint(searchView.topResult))
                            } else if (searchView.topResult.entity_type === "album") {
                                searchView.openAlbum(searchView.topResult.id, resultHint(searchView.topResult))
                            } else if (searchView.topResult.album_mbid) {
                                searchView.openAlbum(searchView.topResult.album_mbid, resultHint(searchView.topResult))
                            } else if (searchView.topResult.artist_mbid) {
                                searchView.openArtist(searchView.topResult.artist_mbid, resultHint(searchView.topResult))
                            }
                        }
                        onPressAndHold: function(mouse) {
                            heroMouse.longPressFired = true
                            searchView.openHeroMenu(heroMouse, mouse.x, mouse.y)
                        }
                    }

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Rectangle {
                            width: 84
                            height: 84
                            radius: searchView.topResult && searchView.topResult.entity_type === "artist" ? 42 : Theme.radiusSm
                            color: Theme.tintColor(searchView.accentHex, 0.3)
                            clip: true

                            Image {
                                id: heroImg
                                anchors.fill: parent
                                source: searchView.topResult && searchView.topResult.cover_path && coreBridge
                                    ? coreBridge.toFileUrl(searchView.topResult.cover_path)
                                    : ""
                                fillMode: Image.PreserveAspectCrop
                                visible: status === Image.Ready
                            }

                            Label {
                                anchors.centerIn: parent
                                visible: heroImg.status !== Image.Ready
                                text: searchView.topResult && searchView.topResult.title
                                    ? searchView.topResult.title.charAt(0).toUpperCase()
                                    : "♪"
                                color: Theme.textPrimary
                                font.pixelSize: 30
                                font.bold: true
                            }
                        }

                        Label {
                            Layout.fillWidth: true
                            text: searchView.topResult ? searchView.topResult.title : ""
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontLg
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        RowLayout {
                            spacing: Theme.spaceSm

                            Label {
                                text: searchView.topResult ? searchView.topResult.subtitle : ""
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                                elide: Text.ElideRight
                            }

                            Rectangle {
                                implicitHeight: 20
                                implicitWidth: typeLbl.implicitWidth + 14
                                radius: Theme.radiusPill
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle

                                Label {
                                    id: typeLbl
                                    anchors.centerIn: parent
                                    text: searchView.topResult ? searchView.topResult.entity_type.toUpperCase() : ""
                                    color: Theme.textPrimary
                                    font.pixelSize: 10
                                    font.bold: true
                                }
                            }
                        }
                    }
                }
            }

            // Songs List
            ColumnLayout {
                visible: tracksModel.count > 0
                    && (searchView.activeFilter === "all" || searchView.activeFilter === "tracks")
                Layout.fillWidth: true
                Layout.alignment: Qt.AlignTop
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Songs")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                // Test/automation alias: exposes the shared KeyboardList API
                // under the documented `searchTracksList` object name while the
                // inner KeyboardList keeps its frozen M16 object name.
                Item {
                    id: searchTracksListContainer
                    objectName: "searchTracksList"
                    Layout.fillWidth: true
                    implicitHeight: searchTracksList.implicitHeight
                    readonly property int count: searchTracksList.count
                    readonly property int currentIndex: searchTracksList.currentIndex
                    readonly property var payload: searchTracksList.payload
                    readonly property bool keyboardActive: searchTracksList.keyboardActive
                    readonly property string listId: searchTracksList.listId

                    function focusFirst() { return searchTracksList.focusFirst() }
                    function focusLast() { return searchTracksList.focusLast() }
                    function focusIndex(i) { return searchTracksList.focusIndex(i) }
                    function move(delta) { return searchTracksList.move(delta) }
                    function reset() { return searchTracksList.reset() }
                    function reveal(i) { return searchTracksList.reveal(i) }
                    function delegateItem(i) { return searchTracksList.delegateItem(i) }
                    function activateCurrent() { return searchTracksList.activateCurrent() }
                    function openMenuCurrent() { return searchTracksList.openMenuCurrent() }

                    KeyboardList {
                        id: searchTracksList
                        anchors.fill: parent
                        listId: "searchTracks"
                        region: "content"
                        accessibleTitle: qsTr("Search Songs")
                        flickable: searchView.contentItem
                        count: tracksModel.count
                        itemAt: function(i) { return tracksModel.get(i) }
                        payloadAt: function(i) {
                            var it = tracksModel.get(i)
                            if (!it) return null
                            return {
                                kind: "track",
                                track: it,
                                trackKey: searchView.canonicalTrackKey(it),
                                title: it.title ? String(it.title) : "",
                                artist: it.artist_name ? String(it.artist_name) : ""
                            }
                        }
                        onActivated: function(i, it) {
                            if (it) searchView.playTrack(it)
                        }
                        onMenuRequested: function(i, it, rowItem) {
                            if (rowItem && typeof rowItem.openTrackMenu === "function") {
                                rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                            }
                        }

                        Repeater {
                            model: tracksModel

                            delegate: TrackRow {
                                objectName: "searchTrackRow"
                                Accessible.name: artistName.length > 0
                                    ? qsTr("Search result track %1 by %2, play track").arg(title).arg(artistName)
                                    : qsTr("Search result track %1, play track").arg(title)
                                required property int index
                                required property var item
                                required title
                                required artistName
                                required property string artistMbid
                                required albumTitle
                                required property string albumMbid
                                required coverUrl
                                required durationMs
                                required durationText
                                required availabilityTier

                                visible: searchView.activeFilter === "tracks" || index < 5
                                Layout.fillWidth: true
                                rowIndex: index
                                trackNumber: index + 1
                                showCover: true
                                showAlbum: searchView.activeFilter === "tracks"
                                keyboardFocused: searchTracksList.keyboardActive && searchTracksList.currentIndex === index
                                selected: searchTracksList.currentIndex === index
                                isLiked: searchView.isTrackLiked(item)
                                isPinned: searchView.pinnedTrackKeys && (searchView.pinnedTrackKeys[item.recording_mbid] === true
                                    || searchView.pinnedTrackKeys[item.track_key] === true)
                                localState: searchView.localStateFor(item)
                                hashtags: searchView.trackHashtags[searchView.canonicalTrackKey(item)] || []
                                showHashtags: true
                                recordingMbid: item && item.recording_mbid ? String(item.recording_mbid) : ""
                                trackKey: searchView.canonicalTrackKey(item)
                                onClicked: {
                                    searchTracksList.focusIndex(index)
                                    searchView.playTrack(item)
                                }
                                onPlayRequested: searchView.playTrack(item)
                                onArtistClicked: {
                                    if (artistMbid.length > 0) {
                                        searchView.openArtist(artistMbid, null)
                                    }
                                }
                                onLikeToggled: searchView.toggleLikeTrack(item)
                                onPlayNextRequested: searchView.playNextTrack(item)
                                onAddToQueueRequested: searchView.addToQueueTrack(item)
                                onChooseStreamSourceRequested: searchView.chooseStreamSourceRequested(item)
                                onAddToPlaylistRequested: searchView.addToPlaylistRequested(item)
                                onPinOfflineRequested: searchView.pinOfflineRequested("track", searchView.canonicalTrackKey(item), [item])
                                onUnpinOfflineRequested: searchView.unpinOfflineRequested("track", searchView.canonicalTrackKey(item), searchView.canonicalTrackKey(item))
                                onStartRadioRequested: searchView.startRadioFromTrack(item)
                                onHashtagSelected: function(key) { searchView.openHashtag(key) }
                                onOpenAlbumRequested: function(mbid, hint) { if (mbid.length > 0) searchView.openAlbum(mbid, hint) }
                                onOpenArtistRequested: function(mbid, hint) { if (mbid.length > 0) searchView.openArtist(mbid, hint) }
                            }
                        }
                    }
                }
            }
        }

        // Cold-load skeleton for the filtered Artists/Albums branches
        Flow {
            objectName: "searchSkeletonGrid"
            visible: searchView.showGridSkeleton
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            Repeater {
                model: 6

                delegate: Skeleton {
                    implicitWidth: 168
                    implicitHeight: 236
                }
            }
        }

        // Artists filter view: responsive grid
        ColumnLayout {
            visible: searchView.activeFilter === "artists" && artistsModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Artists")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ResponsiveMediaGrid {
                id: searchArtistsGrid
                objectName: "searchArtistsGrid"
                Layout.fillWidth: true
                listId: "searchArtists"
                region: "content"
                accessibleName: qsTr("Search Artists")
                flickable: searchView.contentItem
                model: artistsModel
                payloadAt: function(i) {
                    var it = artistsModel.get(i)
                    if (!it) return null
                    return {
                        kind: "artist",
                        item: it,
                        itemId: it.itemId ? String(it.itemId) : (it.mbid ? String(it.mbid) : ""),
                        title: it.title ? String(it.title) : (it.name ? String(it.name) : "")
                    }
                }

                delegate: Component {
                    MediaCard {
                        id: artistGridCard
                        objectName: "searchArtistGridCard"
                        Accessible.name: qsTr("Artist %1, open artist").arg(title)
                        required property int index
                        required property string itemId
                        required title
                        required property var item
                        required property url coverUrl
                        required property string coverPath
                        required accentHex

                        width: searchArtistsGrid.cellWidth
                        height: searchArtistsGrid.cellHeight
                        tabFocusable: false
                        keyboardFocused: searchArtistsGrid.activeFocus && searchArtistsGrid.currentIndex === index
                        selected: searchArtistsGrid.currentIndex === index
                        subtitle: item && item.disambiguation ? item.disambiguation : qsTr("Artist")
                        imageSource: coverUrl
                        circular: true
                        onClicked: {
                            searchArtistsGrid.currentIndex = index
                            searchArtistsGrid.forceActiveFocus()
                            searchView.openArtist(itemId, {
                                title: title,
                                subtitle: item && item.disambiguation ? item.disambiguation : "",
                                cover_thumb_path: coverPath,
                                accent_hex: accentHex
                            })
                        }
                        onMenuRequested: function(x, y) {
                            searchView.openCardMenu(artistGridCard, x, y, "artist", itemId, title)
                        }
                    }
                }
            }
        }

        // Albums filter view: responsive grid
        ColumnLayout {
            visible: searchView.activeFilter === "albums" && albumsModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Albums")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ResponsiveMediaGrid {
                id: searchAlbumsGrid
                objectName: "searchAlbumsGrid"
                Layout.fillWidth: true
                listId: "searchAlbums"
                region: "content"
                accessibleName: qsTr("Search Albums")
                flickable: searchView.contentItem
                model: albumsModel
                payloadAt: function(i) {
                    var it = albumsModel.get(i)
                    if (!it) return null
                    return {
                        kind: "album",
                        item: it,
                        itemId: it.itemId ? String(it.itemId) : (it.release_group_mbid ? String(it.release_group_mbid) : ""),
                        title: it.title ? String(it.title) : ""
                    }
                }

                delegate: Component {
                    MediaCard {
                        id: albumGridCard
                        objectName: "searchAlbumGridCard"
                        Accessible.name: artistName.length > 0
                            ? qsTr("Album %1 by %2, open album").arg(title).arg(artistName)
                            : qsTr("Album %1, open album").arg(title)
                        required property int index
                        required property string itemId
                        required title
                        required property string artistName
                        required property string releaseDate
                        required property string releaseType
                        required property url coverUrl
                        required property string coverPath
                        required accentHex

                        width: searchAlbumsGrid.cellWidth
                        height: searchAlbumsGrid.cellHeight
                        tabFocusable: false
                        keyboardFocused: searchAlbumsGrid.activeFocus && searchAlbumsGrid.currentIndex === index
                        selected: searchAlbumsGrid.currentIndex === index
                        subtitle: releaseDate.length >= 4 && artistName.length > 0
                            ? releaseDate.slice(0, 4) + " • " + artistName
                            : artistName
                        imageSource: coverUrl
                        badgeText: releaseType
                        onClicked: {
                            searchAlbumsGrid.currentIndex = index
                            searchAlbumsGrid.forceActiveFocus()
                            searchView.openAlbum(itemId, {
                                title: title,
                                subtitle: releaseDate,
                                artist_name: artistName,
                                cover_thumb_path: coverPath,
                                accent_hex: accentHex
                            })
                        }
                        onMenuRequested: function(x, y) {
                            searchView.openCardMenu(albumGridCard, x, y, "album", itemId, title)
                        }
                    }
                }
            }
        }

        // Artists Carousel (All view only; preserves the M16 object name/keys)
        ColumnLayout {
            visible: artistsModel.count > 0 && searchView.activeFilter === "all"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Artists")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ListView {
                id: artistsCarousel
                objectName: "searchArtistsCarousel"
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: artistsModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("Artists")

                onActiveFocusChanged: {
                    if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                }
                Keys.onLeftPressed: function(event) {
                    if (currentIndex > 0) {
                        currentIndex -= 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onRightPressed: function(event) {
                    if (currentIndex + 1 < count) {
                        currentIndex += 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onPressed: function(event) {
                    if (event.key === Qt.Key_Home && count > 0) {
                        currentIndex = 0
                        positionViewAtIndex(0, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_End && count > 0) {
                        currentIndex = count - 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (currentItem) {
                            if (event.modifiers & Qt.ShiftModifier) {
                                currentItem.menuRequested(currentItem.width / 2, currentItem.height / 2)
                            } else {
                                currentItem.clicked()
                            }
                        }
                        event.accepted = true
                    }
                }

                delegate: MediaCard {
                    id: artistCardDelegate
                    objectName: "searchArtistCarouselCard"
                    Accessible.name: qsTr("Artist %1, open artist").arg(title)
                    required property int index
                    required property string itemId
                    required title
                    required property var item
                    required property url coverUrl
                    required property string coverPath
                    required accentHex

                    tabFocusable: false
                    keyboardFocused: artistsCarousel.activeFocus && artistsCarousel.currentIndex === index
                    selected: artistsCarousel.currentIndex === index
                    subtitle: item && item.disambiguation ? item.disambiguation : qsTr("Artist")
                    imageSource: coverUrl
                    circular: true
                    onClicked: {
                        artistsCarousel.currentIndex = index
                        artistsCarousel.forceActiveFocus()
                        searchView.openArtist(itemId, { title: title, subtitle: item && item.disambiguation ? item.disambiguation : "", cover_thumb_path: coverPath, accent_hex: accentHex })
                    }
                    onMenuRequested: function(x, y) {
                        searchView.openCardMenu(artistCardDelegate, x, y, "artist", itemId, title)
                    }
                }
            }
        }

        // Albums Carousel (All view only; preserves the M16 object name/keys)
        ColumnLayout {
            visible: albumsModel.count > 0 && searchView.activeFilter === "all"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Albums")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ListView {
                id: albumsCarousel
                objectName: "searchAlbumsCarousel"
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: albumsModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("Albums")

                onActiveFocusChanged: {
                    if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                }
                Keys.onLeftPressed: function(event) {
                    if (currentIndex > 0) {
                        currentIndex -= 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onRightPressed: function(event) {
                    if (currentIndex + 1 < count) {
                        currentIndex += 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onPressed: function(event) {
                    if (event.key === Qt.Key_Home && count > 0) {
                        currentIndex = 0
                        positionViewAtIndex(0, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_End && count > 0) {
                        currentIndex = count - 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (currentItem) {
                            if (event.modifiers & Qt.ShiftModifier) {
                                currentItem.menuRequested(currentItem.width / 2, currentItem.height / 2)
                            } else {
                                currentItem.clicked()
                            }
                        }
                        event.accepted = true
                    }
                }

                delegate: MediaCard {
                    id: albumCardDelegate
                    objectName: "searchAlbumCarouselCard"
                    Accessible.name: artistName.length > 0
                        ? qsTr("Album %1 by %2, open album").arg(title).arg(artistName)
                        : qsTr("Album %1, open album").arg(title)
                    required property int index
                    required property string itemId
                    required title
                    required property string artistName
                    required property string releaseDate
                    required property string releaseType
                    required property url coverUrl
                    required property string coverPath
                    required accentHex

                    tabFocusable: false
                    keyboardFocused: albumsCarousel.activeFocus && albumsCarousel.currentIndex === index
                    selected: albumsCarousel.currentIndex === index
                    subtitle: releaseDate.length >= 4 && artistName.length > 0
                        ? releaseDate.slice(0, 4) + " • " + artistName
                        : artistName
                    imageSource: coverUrl
                    badgeText: releaseType
                    onClicked: {
                        albumsCarousel.currentIndex = index
                        albumsCarousel.forceActiveFocus()
                        searchView.openAlbum(itemId, { title: title, subtitle: releaseDate, artist_name: artistName, cover_thumb_path: coverPath, accent_hex: accentHex })
                    }
                    onMenuRequested: function(x, y) {
                        searchView.openCardMenu(albumCardDelegate, x, y, "album", itemId, title)
                    }
                }
            }
        }

        // Per-branch empty state (never suppressed by a sibling slice)
        Label {
            objectName: "searchEmptyState"
            visible: searchView.showEmptyState
            Layout.alignment: Qt.AlignHCenter
            Layout.topMargin: Theme.spaceLg
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            text: searchView.emptyStateText
            color: Theme.textSecondary
            font.pixelSize: Theme.fontMd
            wrapMode: Text.Wrap
            Accessible.name: text
        }

        Item { implicitHeight: Theme.spaceLg }
    }

    ContextMenuHelper {
        id: searchMenu
        objectName: "contextMenuSearch"
        onActionTriggered: function(actionId) {
            if (actionId === "card_album_play") {
                searchView.playAlbumRequested(searchView.menuCardMbid, false)
            } else if (actionId === "card_album_shuffle") {
                searchView.playAlbumRequested(searchView.menuCardMbid, true)
            } else if (actionId === "card_album_offline") {
                searchView.pinOfflineRequested("album", searchView.menuCardMbid, [])
            } else if (actionId === "card_album_sources") {
                if (searchView.menuCardMbid.length > 0) searchView.openAlbum(searchView.menuCardMbid, { title: searchView.menuCardTitle, open_sources: true })
            } else if (actionId === "card_album_go") {
                if (searchView.menuCardMbid.length > 0) searchView.openAlbum(searchView.menuCardMbid, { title: searchView.menuCardTitle })
            } else if (actionId === "card_album_copy_title") {
                searchMenu.copyViaCore("clipboard.album", {
                    album_mbid: searchView.menuCardMbid,
                    title: searchView.menuCardTitle,
                    field: "title"
                }, qsTr("Copied album title."))
            } else if (actionId === "card_album_copy_mbid") {
                searchMenu.copyViaCore("clipboard.album", {
                    album_mbid: searchView.menuCardMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "card_artist_radio") {
                searchView.startRadioFromArtist(searchView.menuCardMbid, searchView.menuCardTitle)
            } else if (actionId === "card_artist_go") {
                if (searchView.menuCardMbid.length > 0) searchView.openArtist(searchView.menuCardMbid, { title: searchView.menuCardTitle })
            } else if (actionId === "card_artist_copy_name") {
                searchMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: searchView.menuCardMbid,
                    name: searchView.menuCardTitle,
                    field: "name"
                }, qsTr("Copied artist name."))
            } else if (actionId === "card_artist_copy_mbid") {
                searchMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: searchView.menuCardMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "hero_go_album") {
                if (searchView.topResult && searchView.topResult.album_mbid) {
                    searchView.openAlbum(searchView.topResult.album_mbid, resultHint(searchView.topResult))
                }
            } else if (actionId === "hero_go_artist") {
                if (searchView.topResult && searchView.topResult.artist_mbid) {
                    searchView.openArtist(searchView.topResult.artist_mbid, resultHint(searchView.topResult))
                }
            }
        }
    }
    ArchiveDialog {
        id: archiveDialog
        objectName: "searchArchiveDialog"
    }

    // UI M30: destructive clear-all confirmation (M22d OverlayPanel shell).
    OverlayPanel {
        id: clearHistoryConfirm
        objectName: "searchHistoryClearConfirm"
        title: qsTr("Clear recent searches?")
        autoHeight: true
        minWidth: 320
        preferredWidth: 420
        minHeight: 160
        preferredHeight: 220
        closeObjectName: "searchHistoryClearConfirmClose"
        initialFocusItem: searchHistoryClearConfirmCancel
        body: ColumnLayout {
            x: Theme.spaceMd
            width: parent.width - 2 * Theme.spaceMd
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("This permanently deletes all recent searches stored on this device. Search results, playlists and peerpolisd data are not affected.")
                color: Theme.textPrimary
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.fillWidth: true

                Item { Layout.fillWidth: true }

                Button {
                    id: searchHistoryClearConfirmCancel
                    objectName: "searchHistoryClearConfirmCancel"
                    text: qsTr("Cancel")
                    onClicked: clearHistoryConfirm.close()
                }

                Button {
                    objectName: "searchHistoryClearConfirmButton"
                    text: qsTr("Clear all")
                    Accessible.description: qsTr("Permanently deletes all recent searches stored on this device")
                    onClicked: {
                        searchView.confirmClearHistory()
                        clearHistoryConfirm.close()
                    }
                    HoverToolTip {
                        text: qsTr("Permanently deletes the recent searches stored on this device; nothing else is affected")
                    }
                }
            }
        }
    }

}
