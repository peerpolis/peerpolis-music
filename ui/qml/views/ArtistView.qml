import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: artistView

    property string artistMbid: ""
    property bool loading: false
    property string errorMessage: ""
    property string pendingRequestId: ""
    // UI Milestone 96: progressive catalog streaming state.
    property int viewTokenSeq: 0
    property string activeViewToken: ""
    property bool enriching: false
    property bool popularLoading: false
    property bool relatedLoading: false

    property string artistName: ""
    property string disambiguation: ""
    property string country: ""
    property string bio: ""
    property var genres: []
    property var hashtags: []
    property string pendingHashtagsRequestId: ""
    property url avatarUrl: ""
    property url bannerUrl: ""
    property string avatarLocalPath: ""
    property string accentHex: "#1DB954"
    property string activeDiscographyTab: "Albums"
    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})
    property var localTrackStates: ({})
    property bool isFollowed: false
    property bool loaded: false
    property string pendingFollowToggleRequestId: ""
    property string pendingFollowStateRequestId: ""
    property bool followStateKnown: false
    property bool followStateFailed: false
    readonly property bool bridgeReady: typeof coreBridge !== "undefined" && coreBridge !== null && coreBridge.coreConnected
    readonly property bool hasArtistIdentity: artistMbid.length > 0 || artistName.trim().length > 0
    readonly property string displayName: artistName.length > 0
        ? artistName
        : (loading ? qsTr("Loading artist…") : qsTr("Artist"))
    readonly property bool canFollow: hasArtistIdentity && bridgeReady && followStateKnown
        && pendingFollowToggleRequestId.length === 0 && pendingFollowStateRequestId.length === 0
    readonly property string followTooltip: {
        if (!hasArtistIdentity) return qsTr("Select an artist to follow.")
        if (!bridgeReady) return qsTr("Connect to the Go core to follow artists.")
        if (pendingFollowToggleRequestId.length > 0) return qsTr("Saving…")
        if (!followStateKnown) {
            return followStateFailed
                ? qsTr("Follow state unavailable until the artist loads.")
                : qsTr("Checking follow state…")
        }
        return isFollowed ? qsTr("Unfollow \"%1\"").arg(displayName)
                          : qsTr("Follow \"%1\"").arg(displayName)
    }
    readonly property bool canUseHeaderActions: loaded

    function focusPopular() {
        return artistPopularList.focusFirst()
    }

    signal openArtist(string mbid, var hint)
    signal openHashtag(string key)
    signal openAlbum(string mbid, var hint)
    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal startRadioFromArtist(string artistMbid, string artistName)
    signal startRadioFromTrack(var track)
    signal playAlbumRequested(string mbid, bool shuffle)
    signal playNextListRequested(var tracks)
    signal addAllToQueueRequested(var tracks)

    // Card menu target (updated when a MediaCard requests its menu).
    property string cardMenuKind: ""
    property string cardMenuMbid: ""
    property string cardMenuTitle: ""

    function artistMenuContext() {
        return {
            mbid: artistView.artistMbid,
            name: artistView.artistName,
            hasTracks: popularTracksModel.count > 0,
            loading: artistView.loading
        }
    }

    function openArtistMenu(anchor, x, y) {
        artistMenu.openFor(anchor, MenuActions.artist(artistMenuContext()), x, y)
    }

    function openCardMenu(anchor, x, y, kind, itemId, title) {
        artistView.cardMenuKind = kind
        artistView.cardMenuMbid = itemId
        artistView.cardMenuTitle = title
        if (kind === "album") {
            artistMenu.openFor(anchor, MenuActions.albumCard({
                mbid: itemId, title: title, loading: artistView.loading
            }), x, y)
        } else {
            artistMenu.openFor(anchor, MenuActions.artistCard({
                mbid: itemId, name: title, loading: artistView.loading
            }), x, y)
        }
    }
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)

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

    function popularTracksList() {
        var list = []
        for (var i = 0; i < popularTracksAll.length; ++i) {
            list.push(popularTracksAll[i])
        }
        return list
    }

    function requestFollowStatus() {
        if (!bridgeReady || !hasArtistIdentity) return
        if (pendingFollowStateRequestId.length > 0) return
        followStateFailed = false
        pendingFollowStateRequestId = coreBridge.callAsyncParams("library.followedArtists.status", {
            mbid: artistMbid,
            name: artistName
        })
    }

    function toggleFollow() {
        if (!canFollow) return
        pendingFollowToggleRequestId = coreBridge.callAsyncParams("library.followedArtists.toggle", {
            mbid: artistMbid,
            name: artistName.length > 0 ? artistName : artistMbid,
            disambiguation: disambiguation,
            country: country,
            avatar_local_path: avatarLocalPath,
            accent_hex: accentHex
        })
    }

    contentWidth: availableWidth
    clip: true

    JsonListModel { id: popularTracksModel; objectName: "artistPopularModel" }

    // UI M77: the catalog returns popular tracks in rank order. Show the first
    // ten above the discography and reveal ten more per request; never invent a
    // score, and keep the catalog order as the stable rank.
    property var popularTracksAll: []
    property int popularVisibleCount: 10
    readonly property int popularBatchSize: 10
    readonly property bool popularHasMore: popularVisibleCount < popularTracksAll.length
    readonly property bool popularEmpty: loaded && !loading && !popularLoading && popularTracksAll.length === 0

    function normalizePopularTracks(items) {
        var out = []
        var seen = ({})
        var list = items ? items : []
        for (var i = 0; i < list.length; ++i) {
            var it = list[i]
            if (!it) continue
            var key = it.recording_mbid ? String(it.recording_mbid) : ""
            if (key.length === 0) key = artistView.canonicalTrackKey(it)
            if (key.length === 0) key = String(it.title || "") + "|" + String(it.artist_name || "")
            if (seen[key]) continue
            seen[key] = true
            out.push(it)
        }
        return out
    }

    function refreshPopularModel() {
        popularTracksModel.setItems(popularTracksAll.slice(0, popularVisibleCount))
    }

    function showMorePopular() {
        popularVisibleCount = Math.min(popularTracksAll.length, popularVisibleCount + popularBatchSize)
        refreshPopularModel()
    }
    JsonListModel { id: albumsModel; objectName: "artistAlbumsModel" }
    JsonListModel { id: singlesModel; objectName: "artistSinglesModel" }
    JsonListModel { id: compilationsModel; objectName: "artistCompilationsModel" }
    JsonListModel { id: liveModel; objectName: "artistLiveModel" }
    JsonListModel { id: relatedArtistsModel; objectName: "artistRelatedArtistsModel" }

    readonly property var discographyTabs: [
        { key: "Albums", label: qsTr("Albums"), model: albumsModel },
        { key: "Singles", label: qsTr("Singles & EPs"), model: singlesModel },
        { key: "Compilations", label: qsTr("Compilations"), model: compilationsModel },
        { key: "Live", label: qsTr("Live"), model: liveModel }
    ]

    function activeDiscographyModel() {
        switch (activeDiscographyTab) {
        case "Singles": return singlesModel
        case "Compilations": return compilationsModel
        case "Live": return liveModel
        default: return albumsModel
        }
    }

    function leaveView() {
        if (activeViewToken.length > 0 && typeof coreBridge !== "undefined" && coreBridge && coreBridge.coreConnected) {
            coreBridge.callAsyncParams("catalog.cancel", {
                kind: "artist",
                view_token: activeViewToken
            })
        }
        activeViewToken = ""
        pendingRequestId = ""
        loading = false
        enriching = false
        popularLoading = false
        relatedLoading = false
    }

    function resetForNavigation(mbid, hint) {
        artistMbid = mbid ? mbid.trim() : ""
        loading = false
        loaded = false
        errorMessage = ""
        pendingRequestId = ""
        enriching = false
        popularLoading = false
        relatedLoading = false
        pendingFollowToggleRequestId = ""
        pendingFollowStateRequestId = ""
        followStateKnown = false
        followStateFailed = false
        artistName = hint && hint.title ? hint.title : ""
        disambiguation = hint && hint.subtitle ? hint.subtitle : ""
        country = ""
        bio = ""
        genres = []
        hashtags = []
        pendingHashtagsRequestId = ""
        avatarLocalPath = hint && hint.cover_thumb_path ? hint.cover_thumb_path : ""
        avatarUrl = avatarLocalPath.length > 0 && coreBridge ? coreBridge.toFileUrl(avatarLocalPath) : ""
        bannerUrl = ""
        accentHex = hint && hint.accent_hex ? hint.accent_hex : "#1DB954"
        activeDiscographyTab = "Albums"
        isFollowed = false
        cardMenuKind = ""
        cardMenuMbid = ""
        cardMenuTitle = ""
        popularTracksAll = []
        popularVisibleCount = 10
        popularTracksModel.clear()
        artistPopularList.reset()
        albumsModel.clear()
        singlesModel.clear()
        compilationsModel.clear()
        liveModel.clear()
        relatedArtistsModel.clear()
        if (contentItem) {
            contentItem.contentY = 0
            contentItem.contentX = 0
        }
        requestFollowStatus()
    }

    function applyArtist(data) {
        artistName = data && data.name ? data.name : ""
        disambiguation = data && data.disambiguation ? data.disambiguation : ""
        country = data && data.country ? data.country : ""
        bio = data && data.bio ? data.bio : ""
        genres = data && data.genres ? data.genres : []
        if (data && data.accent_hex) accentHex = data.accent_hex
        var nextAvatar = data && data.avatar_local_path ? data.avatar_local_path : ""
        if (nextAvatar.length === 0) nextAvatar = avatarLocalPath
        avatarLocalPath = nextAvatar
        avatarUrl = avatarLocalPath.length > 0 && coreBridge ? coreBridge.toFileUrl(avatarLocalPath) : ""
        if (data && data.banner_local_path && coreBridge) bannerUrl = coreBridge.toFileUrl(data.banner_local_path)
        if (!followStateKnown) {
            isFollowed = !!(data && data.is_followed)
            followStateKnown = true
            followStateFailed = false
        }
        if (artistName.length === 0 && data && data.name) artistName = data.name
        popularTracksAll = normalizePopularTracks(data && data.popular_tracks ? data.popular_tracks : [])
        popularVisibleCount = Math.min(popularBatchSize, popularTracksAll.length)
        refreshPopularModel()
        albumsModel.setItems(data && data.albums ? data.albums : [])
        singlesModel.setItems(data && data.singles_and_eps ? data.singles_and_eps : [])
        compilationsModel.setItems(data && data.compilations ? data.compilations : [])
        liveModel.setItems(data && data.live_albums ? data.live_albums : [])
        relatedArtistsModel.setItems(data && data.similar_artists ? data.similar_artists : [])
        if (albumsModel.count > 0) activeDiscographyTab = "Albums"
        else if (singlesModel.count > 0) activeDiscographyTab = "Singles"
        else if (compilationsModel.count > 0) activeDiscographyTab = "Compilations"
        else if (liveModel.count > 0) activeDiscographyTab = "Live"
        enriching = !!(data && data.enriching)
        popularLoading = enriching && popularTracksAll.length === 0
        relatedLoading = enriching && relatedArtistsModel.count === 0
        loaded = true
        pendingRequestId = ""
        requestHashtags()
    }

    // UI Milestone 80: chips are derived locally by Go; the view only asks for
    // this artist's tags and renders them. No tag text ever comes from QML.
    function requestHashtags() {
        hashtags = []
        pendingHashtagsRequestId = ""
        if (artistMbid.length === 0 || !bridgeReady) return
        pendingHashtagsRequestId = coreBridge.callAsyncParams("library.hashtags.forEntities", {
            entities: [{ kind: "artist", id: artistMbid }],
            limit: 6
        })
    }

    function loadArtist(mbid, hint) {
        resetForNavigation(mbid, hint)
        if (artistMbid.length === 0) return
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) {
            errorMessage = qsTr("Artist details are unavailable while the Go core is disconnected.")
            return
        }
        loading = true
        viewTokenSeq += 1
        activeViewToken = "artist-" + viewTokenSeq
        pendingRequestId = coreBridge.callAsyncParams("catalog.artist", {
            mbid: artistMbid,
            progressive: true,
            view_token: activeViewToken
        })
    }

    function applyArtistPatch(p) {
        if (!p) return
        var section = String(p.section || "")
        if (section === "popular_tracks") {
            var tracks = p.popular_tracks && p.popular_tracks.length !== undefined ? p.popular_tracks : []
            popularTracksAll = normalizePopularTracks(tracks)
            popularVisibleCount = Math.min(popularBatchSize, popularTracksAll.length)
            refreshPopularModel()
            popularLoading = false
        } else if (section === "popular_availability") {
            var patches = p.tracks && p.tracks.length !== undefined ? p.tracks : []
            var tiers = ({})
            for (var i = 0; i < patches.length; ++i) {
                var tr = patches[i]
                if (!tr) continue
                var tier = tr.availability_tier ? String(tr.availability_tier) : ""
                if (tier.length === 0) continue
                var recId = tr.recording_mbid ? String(tr.recording_mbid) : ""
                var tkey = tr.track_key ? String(tr.track_key) : ""
                if (recId.length > 0) tiers[recId] = tier
                if (tkey.length > 0) tiers[tkey] = tier
            }
            var updated = []
            for (var j = 0; j < popularTracksAll.length; ++j) {
                var item = Object.assign({}, popularTracksAll[j])
                var key = item.recording_mbid ? String(item.recording_mbid) : canonicalTrackKey(item)
                var pkey = item.track_key ? String(item.track_key) : ""
                var nextTier = tiers[key] ? tiers[key] : (pkey.length > 0 && tiers[pkey] ? tiers[pkey] : "")
                if (nextTier.length > 0) item.availability_tier = nextTier
                updated.push(item)
            }
            popularTracksAll = updated
            for (var k = 0; k < patches.length; ++k) {
                var pt = patches[k]
                if (!pt) continue
                var patchKey = pt.track_key ? String(pt.track_key) : (pt.recording_mbid ? String(pt.recording_mbid) : "")
                var patchTier = pt.availability_tier ? String(pt.availability_tier) : ""
                if (patchKey.length > 0 && patchTier.length > 0) {
                    popularTracksModel.patchItemById(patchKey, { availability_tier: patchTier })
                }
            }
        } else if (section === "enrichment") {
            if (p.bio && String(p.bio).length > 0) artistView.bio = String(p.bio)
            if (p.avatar_local_path && String(p.avatar_local_path).length > 0) {
                artistView.avatarLocalPath = String(p.avatar_local_path)
                artistView.avatarUrl = coreBridge ? coreBridge.toFileUrl(artistView.avatarLocalPath) : ""
            }
            if (p.banner_local_path && String(p.banner_local_path).length > 0 && coreBridge) {
                artistView.bannerUrl = coreBridge.toFileUrl(String(p.banner_local_path))
            }
            if (p.accent_hex && String(p.accent_hex).length > 0) {
                artistView.accentHex = String(p.accent_hex)
            }
        } else if (section === "similar_artists") {
            var similar = p.similar_artists && p.similar_artists.length !== undefined ? p.similar_artists : []
            relatedArtistsModel.setItems(similar)
            relatedLoading = false
        } else if (section === "similar_artist_avatar") {
            var targetId = p.target_mbid ? String(p.target_mbid) : ""
            var avatarPatch = {}
            if (p.avatar_local_path && String(p.avatar_local_path).length > 0) {
                avatarPatch.avatar_local_path = String(p.avatar_local_path)
            }
            if (p.accent_hex && String(p.accent_hex).length > 0) {
                avatarPatch.accent_hex = String(p.accent_hex)
            }
            if (targetId.length > 0 && Object.keys(avatarPatch).length > 0) {
                relatedArtistsModel.patchItemById(targetId, avatarPatch)
            }
        } else if (section === "album_cover") {
            var bucket = String(p.bucket || "albums")
            var rgId = p.release_group_mbid ? String(p.release_group_mbid) : ""
            var coverPatch = {}
            if (p.cover_thumb_path && String(p.cover_thumb_path).length > 0) {
                coverPatch.cover_thumb_path = String(p.cover_thumb_path)
            }
            if (p.accent_hex && String(p.accent_hex).length > 0) {
                coverPatch.accent_hex = String(p.accent_hex)
            }
            if (rgId.length > 0 && Object.keys(coverPatch).length > 0) {
                var bucketModel = bucket === "singles" ? singlesModel
                    : (bucket === "compilations" ? compilationsModel
                    : (bucket === "live" ? liveModel : albumsModel))
                bucketModel.patchItemById(rgId, coverPatch)
            }
        } else if (section === "done") {
            artistView.enriching = false
            artistView.popularLoading = false
            artistView.relatedLoading = false
        }
    }

    Connections {
        target: coreBridge
        function onCoreEvent(eventType, payloadJson) {
            if (eventType !== "catalog.artist.patch") return
            var p = null
            try { p = JSON.parse(payloadJson) } catch (e) { return }
            if (!p) return
            if (String(p.mbid || "") !== artistView.artistMbid) return
            if (artistView.activeViewToken.length > 0
                    && String(p.view_token || "") !== artistView.activeViewToken) return
            artistView.applyArtistPatch(p)
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "library.followedArtists.status" && requestId === artistView.pendingFollowStateRequestId) {
                artistView.pendingFollowStateRequestId = ""
                if (ok) {
                    artistView.followStateKnown = true
                    artistView.followStateFailed = false
                    artistView.isFollowed = !!(data && data.followed)
                    if (artistView.artistName.length === 0 && data && data.name) {
                        artistView.artistName = data.name
                    }
                } else {
                    artistView.followStateKnown = false
                    artistView.followStateFailed = true
                }
                return
            }
            if (method === "library.followedArtists.toggle" && requestId === artistView.pendingFollowToggleRequestId) {
                artistView.pendingFollowToggleRequestId = ""
                if (ok) {
                    artistView.isFollowed = !!(data && data.followed)
                    artistView.followStateKnown = true
                    artistView.followStateFailed = false
                } else {
                    ToastService.show(qsTr("Could not update follow state: %1").arg(error), "error",
                                      "artist-follow-" + artistView.artistMbid)
                }
                return
            }
            if (method === "library.hashtags.forEntities" && requestId === artistView.pendingHashtagsRequestId) {
                artistView.pendingHashtagsRequestId = ""
                if (ok && data && data.entities && data.entities.length > 0
                        && data.entities[0].hashtags) {
                    artistView.hashtags = data.entities[0].hashtags
                }
                return
            }
            if (requestId !== artistView.pendingRequestId || method !== "catalog.artist") return
            artistView.loading = false
            if (!ok) {
                artistView.errorMessage = error
                artistView.loaded = false
                artistView.pendingRequestId = ""
                return
            }
            artistView.applyArtist(data)
        }

        function onCoreConnectedChanged() {
            if (artistView.bridgeReady && artistView.hasArtistIdentity && !artistView.followStateKnown) {
                artistView.requestFollowStatus()
            }
        }
    }

    ColumnLayout {
        width: artistView.availableWidth
        spacing: Theme.spaceLg

        // Dynamic Ambient Banner Header
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: artistHeroGrid.implicitHeight + Theme.spaceLg * 2
            color: Theme.bgElevated
            clip: true

            Image {
                id: bannerImage
                anchors.fill: parent
                source: artistView.bannerUrl
                fillMode: Image.PreserveAspectCrop
                opacity: 0.45
                visible: status === Image.Ready
            }

            // Cover mosaic fallback when no explicit banner is present
            Row {
                anchors.fill: parent
                visible: bannerImage.status !== Image.Ready && albumsModel.count > 0
                opacity: 0.24

                Repeater {
                    model: Math.min(4, albumsModel.count)
                    delegate: Image {
                        required property int index
                        width: parent.width / Math.max(1, Math.min(4, albumsModel.count))
                        height: parent.height
                        source: {
                            var alb = albumsModel.get(index)
                            return alb && alb.cover_thumb_path && coreBridge
                                ? coreBridge.toFileUrl(alb.cover_thumb_path)
                                : ""
                        }
                        fillMode: Image.PreserveAspectCrop
                    }
                }
            }

            Rectangle {
                anchors.fill: parent
                gradient: Gradient {
                    GradientStop { position: 0.0; color: Theme.tintColor(artistView.accentHex, 0.52) }
                    GradientStop { position: 1.0; color: Theme.bgSurface }
                }
            }

            GridLayout {
                id: artistHeroGrid
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                columns: artistView.availableWidth < 560 ? 1 : 2
                columnSpacing: Theme.spaceLg
                rowSpacing: Theme.spaceMd

                // Circular Artist Avatar
                Rectangle {
                    Layout.preferredWidth: 148
                    Layout.preferredHeight: 148
                    Layout.alignment: artistView.availableWidth < 560 ? Qt.AlignHCenter : Qt.AlignVCenter
                    width: 148
                    height: 148
                    radius: 74
                    color: Theme.tintColor(artistView.accentHex, 0.35)
                    border.color: Theme.tintColor(artistView.accentHex, 0.8)
                    border.width: 2
                    clip: true

                    Image {
                        id: avatarImg
                        anchors.fill: parent
                        source: artistView.avatarUrl
                        fillMode: Image.PreserveAspectCrop
                        visible: status === Image.Ready
                    }

                    Label {
                        anchors.centerIn: parent
                        visible: avatarImg.status !== Image.Ready && artistView.artistName.length > 0
                        text: artistView.artistName.charAt(0).toUpperCase()
                        color: Theme.textPrimary
                        font.pixelSize: 52
                        font.bold: true
                    }

                    Icon {
                        anchors.centerIn: parent
                        visible: avatarImg.status !== Image.Ready && artistView.artistName.length === 0 && !artistView.loading
                        name: "music_note"
                        size: Theme.iconLg
                        color: Theme.textPrimary
                    }

                    Skeleton {
                        objectName: "artistHeaderSkeleton"
                        anchors.fill: parent
                        visible: artistView.artistMbid.length > 0 && artistView.loading && !artistView.loaded
                        radius: width / 2
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    Layout.alignment: Qt.AlignBottom
                    spacing: Theme.spaceXs

                    Label {
                        text: qsTr("ARTIST")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }

                    Label {
                        Layout.fillWidth: true
                        visible: artistView.artistName.length > 0 || (!artistView.loading && artistView.artistMbid.length === 0)
                        text: artistView.artistName.length > 0
                            ? artistView.artistName
                            : (artistView.artistMbid.length > 0 ? artistView.displayName : qsTr("Select an Artist"))
                        color: Theme.textPrimary
                        font.pixelSize: 36
                        font.bold: true
                        elide: Text.ElideRight
                    }

                    Skeleton {
                        objectName: "artistNameSkeleton"
                        Layout.fillWidth: true
                        Layout.preferredHeight: 38
                        Layout.maximumWidth: 420
                        variant: "text"
                        visible: artistView.artistMbid.length > 0 && artistView.loading && !artistView.loaded
                    }

                    RowLayout {
                        spacing: Theme.spaceSm

                        Label {
                            visible: artistView.country.length > 0
                            text: artistView.country
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: artistView.disambiguation.length > 0
                            text: artistView.country.length > 0 ? "• " + artistView.disambiguation : artistView.disambiguation
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            elide: Text.ElideRight
                            Layout.fillWidth: true
                        }
                    }

                    HashtagChipRow {
                        objectName: "artistHashtagRow"
                        Layout.fillWidth: true
                        tags: artistView.hashtags
                        maxVisible: 6
                        onActivated: function(key) { artistView.openHashtag(key) }
                    }

                    // UI Milestone 80: until the local index has indexed this artist,
                    // keep the MusicBrainz genres visible but non-navigable.
                    Flow {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs
                        visible: artistView.genres.length > 0 && artistView.hashtags.length === 0

                        Repeater {
                            model: artistView.genres
                            delegate: Rectangle {
                                required property string modelData
                                implicitHeight: 22
                                implicitWidth: genreLbl.implicitWidth + 14
                                radius: Theme.radiusPill
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle

                                Label {
                                    id: genreLbl
                                    anchors.centerIn: parent
                                    text: modelData
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                }
                            }
                        }
                    }

                    Flow {
                        visible: artistView.hasArtistIdentity
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        spacing: Theme.spaceSm
                        Layout.topMargin: Theme.spaceXs

                        Button {
                            id: playTopBtn
                            objectName: "artistPlayButton"
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            enabled: artistView.canUseHeaderActions && popularTracksModel.count > 0
                            Accessible.name: qsTr("Play the artist's most popular tracks in order")
                            HoverToolTip { text: qsTr("Play the artist's most popular tracks in order") }
                            onClicked: artistView.playTrackList(artistView.popularTracksList(), 0, false)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: playTopBtn.enabled ? (playTopBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                            }
                            contentItem: RowLayout {
                                spacing: 4
                                Icon {
                                    name: "play_arrow"
                                    size: Theme.iconSm
                                    color: playTopBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                }
                                Label {
                                    text: qsTr("Play Top Tracks")
                                    color: playTopBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                    font.bold: true
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }
                        }

                        Button {
                            id: followBtn
                            objectName: "artistFollowButton"
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            enabled: artistView.canFollow
                            text: artistView.isFollowed ? qsTr("Following") : qsTr("Follow")
                            Accessible.name: artistView.followTooltip
                            Accessible.description: artistView.canFollow
                                ? qsTr("Current state: %1").arg(followBtn.text)
                                : artistView.followTooltip
                            onClicked: artistView.toggleFollow()
                            HoverToolTip {
                                objectName: "artistFollowTooltip"
                                text: artistView.followTooltip
                            }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: artistView.isFollowed ? Theme.bgHover : Theme.bgSurface
                                border.color: artistView.isFollowed ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                            }
                            contentItem: RowLayout {
                                spacing: 4
                                Icon {
                                    visible: artistView.isFollowed
                                    name: "check"
                                    size: Theme.iconXs
                                    color: Theme.accent
                                }
                                Label {
                                    objectName: "artistFollowLabel"
                                    text: followBtn.text
                                    color: artistView.isFollowed ? Theme.accent : Theme.textPrimary
                                    font.bold: true
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }
                        }

                        RadioActionButton {
                            objectName: "artistStartRadioButton"
                            actionEnabled: artistView.canUseHeaderActions
                            onRadioRequested: artistView.startRadioFromArtist(artistView.artistMbid, artistView.artistName)
                        }

                        ToolButton {
                            id: artistMoreBtn
                            objectName: "artistMenuButton"
                            implicitWidth: 30
                            implicitHeight: 30
                            onClicked: artistView.openArtistMenu(artistMoreBtn, artistMoreBtn.width, artistMoreBtn.height)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: artistMoreBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: "more_horiz"
                                size: Theme.iconSm
                                color: artistMoreBtn.hovered ? Theme.textPrimary : Theme.textMuted
                            }
                            HoverToolTip { text: qsTr("Artist actions") }
                            Accessible.name: qsTr("Artist actions")
                        }
                    }
                }

            }
        }

        // Error state
        Label {
            visible: artistView.errorMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            text: artistView.errorMessage
            color: Theme.statusError
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        // Popular tracks skeleton
        ColumnLayout {
            visible: artistView.loading && !artistView.loaded
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm
            Repeater {
                model: 4
                delegate: Item {
                    required property int index
                    objectName: "artistPopularSkeleton"
                    Layout.fillWidth: true
                    Layout.preferredHeight: 54
                    RowLayout {
                        anchors.fill: parent
                        spacing: Theme.spaceMd
                        Skeleton { Layout.preferredWidth: 40; Layout.preferredHeight: 40 }
                        Skeleton { Layout.fillWidth: true; Layout.preferredHeight: 14; variant: "text" }
                    }
                }
            }
        }

        // UI Milestone 96: inline popular skeleton while ListenBrainz is in flight.
        ColumnLayout {
            visible: artistView.loaded && artistView.popularLoading && popularTracksModel.count === 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm
            Repeater {
                model: 3
                delegate: Item {
                    required property int index
                    objectName: "artistPopularInlineSkeleton"
                    Layout.fillWidth: true
                    Layout.preferredHeight: 54
                    RowLayout {
                        anchors.fill: parent
                        spacing: Theme.spaceMd
                        Skeleton { Layout.preferredWidth: 40; Layout.preferredHeight: 40 }
                        Skeleton { Layout.fillWidth: true; Layout.preferredHeight: 14; variant: "text" }
                    }
                }
            }
        }

        // Popular Tracks
        ColumnLayout {
            visible: popularTracksAll.length > 0 || popularEmpty
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Popular Tracks")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    objectName: "artistPopularCountLabel"
                    visible: popularTracksAll.length > 0
                    text: qsTr("Top %1").arg(popularTracksAll.length)
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                }

                Button {
                    objectName: "artistPopularShowMore"
                    visible: artistView.popularHasMore
                    text: qsTr("Show %1 more").arg(Math.min(artistView.popularBatchSize, artistView.popularTracksAll.length - artistView.popularVisibleCount))
                    Accessible.name: qsTr("Show more popular tracks")
                    onClicked: artistView.showMorePopular()
                }
            }

            Label {
                objectName: "artistPopularEmpty"
                visible: artistView.popularEmpty
                Layout.fillWidth: true
                text: qsTr("No popularity data for this artist yet. Browse the discography below.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }

            KeyboardList {
                id: artistPopularList
                Layout.fillWidth: true
                listId: "artistPopular"
                region: "content"
                accessibleTitle: qsTr("Popular Tracks")
                flickable: artistView.contentItem
                count: popularTracksModel.count
                itemAt: function(i) { return popularTracksModel.get(i) }
                payloadAt: function(i) {
                    var it = popularTracksModel.get(i)
                    if (!it) return null
                    return {
                        kind: "track",
                        track: it,
                        trackKey: artistView.canonicalTrackKey(it),
                        title: it.title ? String(it.title) : "",
                        artist: it.artist_name ? String(it.artist_name) : artistView.artistName
                    }
                }
                onActivated: function(i, it) {
                    artistView.playTrackList(artistView.popularTracksList(), i, false)
                }
                onMenuRequested: function(i, it, rowItem) {
                    if (rowItem && typeof rowItem.openTrackMenu === "function") {
                        rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                    }
                }

                Repeater {
                    model: popularTracksModel

                    delegate: TrackRow {
                        objectName: "artistPopularTrackRow"
                        Accessible.name: artistName.length > 0
                            ? qsTr("Popular track %1 by %2, play track").arg(title).arg(artistName)
                            : qsTr("Popular track %1, play track").arg(title)
                        required property int index
                        required property var item
                        required title
                        required artistName
                        required albumTitle
                        required property string albumMbid
                        required durationMs
                        required durationText
                        required availabilityTier

                        Layout.fillWidth: true
                        rowIndex: index
                        trackNumber: index + 1
                        showCover: false
                        showAlbum: true
                        keyboardFocused: artistPopularList.keyboardActive && artistPopularList.currentIndex === index
                        selected: artistPopularList.currentIndex === index
                        isLiked: artistView.isTrackLiked(item)
                        isPinned: artistView.isTrackPinned(item)
                        localState: artistView.localStateFor(item)
                        recordingMbid: item && item.recording_mbid ? String(item.recording_mbid) : ""
                        trackKey: artistView.canonicalTrackKey(item)
                        onClicked: {
                            artistPopularList.focusIndex(index)
                            artistView.playTrackList(artistView.popularTracksList(), index, false)
                        }
                        onPlayRequested: artistView.playTrackList(artistView.popularTracksList(), index, false)
                        onLikeToggled: artistView.toggleLikeTrack(item)
                        onPlayNextRequested: artistView.playNextTrack(item)
                        onAddToQueueRequested: artistView.addToQueueTrack(item)
                        onChooseStreamSourceRequested: artistView.chooseStreamSourceRequested(item)
                        onAddToPlaylistRequested: artistView.addToPlaylistRequested(item)
                        onPinOfflineRequested: artistView.pinOfflineRequested("track", artistView.canonicalTrackKey(item), [item])
                        onUnpinOfflineRequested: artistView.unpinOfflineRequested("track", artistView.canonicalTrackKey(item), artistView.canonicalTrackKey(item))
                        onStartRadioRequested: artistView.startRadioFromTrack(item)
                        onOpenAlbumRequested: function(mbid, hint) { if (mbid.length > 0) artistView.openAlbum(mbid, hint) }
                        onOpenArtistRequested: function(mbid, hint) { if (mbid.length > 0) artistView.openArtist(mbid, hint) }
                    }
                }
            }

            Label {
                visible: artistView.popularTracksAll.length > 0
                Layout.fillWidth: true
                text: qsTr("Rankings come from the catalog; tracks not available locally fall back to other sources.")
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }

        // Discography skeleton
        Flow {
            visible: artistView.loading && !artistView.loaded
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd
            Repeater {
                model: 4
                delegate: Skeleton {
                    required property int index
                    objectName: "artistDiscographySkeleton"
                    implicitWidth: Theme.mediaCardWidth
                    implicitHeight: Theme.mediaCardHeight
                }
            }
        }

        // Tabbed Discography
        ColumnLayout {
            visible: albumsModel.count > 0 || singlesModel.count > 0 || compilationsModel.count > 0 || liveModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Discography")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Item { Layout.fillWidth: true }

                Repeater {
                    model: artistView.discographyTabs

                    delegate: Button {
                        id: discTabBtn
                        objectName: "artistDiscographyTab_" + (modelData && modelData.key ? String(modelData.key).toLowerCase() : "")
                        required property var modelData
                        readonly property bool selected: artistView.activeDiscographyTab === modelData.key
                        readonly property int itemCount: modelData.model ? modelData.model.count : 0

                        visible: itemCount > 0
                        text: modelData.label + " (" + itemCount + ")"
                        implicitHeight: 30
                        Accessible.checkable: true
                        Accessible.checked: discTabBtn.selected
                        onClicked: artistView.activeDiscographyTab = modelData.key
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: discTabBtn.selected
                                ? Theme.textPrimary
                                : (discTabBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: discTabBtn.text
                            color: discTabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: discTabBtn.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }

            Flow {
                objectName: "artistDiscographyGrid"
                Layout.fillWidth: true
                spacing: Theme.spaceMd

                Repeater {
                    model: artistView.activeDiscographyModel()

                    delegate: MediaCard {
                        id: albumCardDelegate
                        objectName: "artistAlbumCard"
                        Accessible.name: releaseType.length > 0
                            ? qsTr("Album %1, %2, open album").arg(title).arg(releaseType)
                            : qsTr("Album %1, open album").arg(title)
                        required property string itemId
                        required title
                        required property string releaseDate
                        required property string releaseType
                        required property url coverUrl
                        required property string coverPath
                        required accentHex

                        subtitle: releaseDate.length >= 4 ? releaseDate.slice(0, 4) + " • " + releaseType : releaseType
                        imageSource: coverUrl
                        onClicked: artistView.openAlbum(itemId, { title: title, subtitle: releaseDate, artist_name: artistView.artistName, artist_mbid: artistView.artistMbid, cover_thumb_path: coverPath, accent_hex: accentHex })
                        onMenuRequested: function(x, y) {
                            artistView.openCardMenu(albumCardDelegate, x, y, "album", itemId, title)
                        }
                    }
                }
            }
        }

        // Biography
        Rectangle {
            visible: artistView.bio.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: bioCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: bioCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("About")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: artistView.bio
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                    lineHeight: 1.4
                }
            }
        }

        // Related Artists
        ColumnLayout {
            visible: relatedArtistsModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Fans Also Like")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ListView {
                id: relatedArtistsCarousel
                objectName: "artistRelatedCarousel"
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: relatedArtistsModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("Fans Also Like")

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
                    id: relatedArtistDelegate
                    objectName: "artistRelatedCard"
                    Accessible.name: qsTr("Related artist %1, open artist").arg(title)
                    required property int index
                    required property string itemId
                    required title
                    required property url coverUrl
                    required property string coverPath
                    required accentHex

                    tabFocusable: false
                    keyboardFocused: relatedArtistsCarousel.activeFocus && relatedArtistsCarousel.currentIndex === index
                    selected: relatedArtistsCarousel.currentIndex === index
                    subtitle: qsTr("Artist")
                    imageSource: coverUrl
                    circular: true
                    onClicked: {
                        relatedArtistsCarousel.currentIndex = index
                        relatedArtistsCarousel.forceActiveFocus()
                        artistView.openArtist(itemId, { title: title, cover_thumb_path: coverPath, accent_hex: accentHex })
                    }
                    onMenuRequested: function(x, y) {
                        artistView.openCardMenu(relatedArtistDelegate, x, y, "artist", itemId, title)
                    }
                }
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }

    ContextMenuHelper {
        id: artistMenu
        objectName: "contextMenuArtist"
        onActionTriggered: function(actionId) {
            if (actionId === "artist_play_top") {
                artistView.playTrackList(artistView.popularTracksList(), 0, false)
            } else if (actionId === "artist_shuffle_top") {
                artistView.playTrackList(artistView.popularTracksList(), 0, true)
            } else if (actionId === "artist_play_next") {
                artistView.playNextListRequested(artistView.popularTracksList())
            } else if (actionId === "artist_add_queue") {
                artistView.addAllToQueueRequested(artistView.popularTracksList())
            } else if (actionId === "artist_radio") {
                artistView.startRadioFromArtist(artistView.artistMbid, artistView.artistName)
            } else if (actionId === "artist_copy_name") {
                artistMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: artistView.artistMbid,
                    name: artistView.artistName,
                    field: "name"
                }, qsTr("Copied artist name."))
            } else if (actionId === "artist_copy_mbid") {
                artistMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: artistView.artistMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "card_artist_radio") {
                artistView.startRadioFromArtist(artistView.cardMenuMbid, artistView.cardMenuTitle)
            } else if (actionId === "card_artist_copy_name") {
                artistMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: artistView.cardMenuMbid,
                    name: artistView.cardMenuTitle,
                    field: "name"
                }, qsTr("Copied artist name."))
            } else if (actionId === "card_artist_copy_mbid") {
                artistMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: artistView.cardMenuMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "card_album_play") {
                artistView.playAlbumRequested(artistView.cardMenuMbid, false)
            } else if (actionId === "card_album_shuffle") {
                artistView.playAlbumRequested(artistView.cardMenuMbid, true)
            } else if (actionId === "card_album_offline") {
                artistView.pinOfflineRequested("album", artistView.cardMenuMbid, [])
            } else if (actionId === "card_album_sources") {
                if (artistView.cardMenuMbid.length > 0) artistView.openAlbum(artistView.cardMenuMbid, { title: artistView.cardMenuTitle, artist_name: artistView.artistName, artist_mbid: artistView.artistMbid, open_sources: true })
            } else if (actionId === "card_album_go") {
                if (artistView.cardMenuMbid.length > 0) artistView.openAlbum(artistView.cardMenuMbid, { title: artistView.cardMenuTitle, artist_name: artistView.artistName, artist_mbid: artistView.artistMbid })
            } else if (actionId === "card_album_copy_title") {
                artistMenu.copyViaCore("clipboard.album", {
                    album_mbid: artistView.cardMenuMbid,
                    title: artistView.cardMenuTitle,
                    field: "title"
                }, qsTr("Copied album title."))
            } else if (actionId === "card_album_copy_mbid") {
                artistMenu.copyViaCore("clipboard.album", {
                    album_mbid: artistView.cardMenuMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "card_artist_go") {
                if (artistView.cardMenuMbid.length > 0) artistView.openArtist(artistView.cardMenuMbid, { title: artistView.cardMenuTitle })
            }
        }
    }
}
