pragma Singleton

import QtQuick

// Single source of truth for context-menu actions (UI Milestone 13, D1/D2–D5).
//
// Builders are pure: a plain context object goes in, a frozen action array comes
// out. They never call the bridge and never mutate the context, which is what
// lets the offscreen tests assert enablement, reasons and row counts directly.
QtObject {
    id: menuActions

    readonly property int maxRows: 16

    function isLocalId(id) {
        return String(id || "").indexOf("local:") === 0
    }

    function shareableStreamUrl(url) {
        var raw = String(url || "").toLowerCase()
        if (raw.length === 0) return false
        var rest = ""
        if (raw.indexOf("http://") === 0) rest = raw.substring(7)
        else if (raw.indexOf("https://") === 0) rest = raw.substring(8)
        else return false
        return rest.indexOf("127.") === 0
            || rest.indexOf("localhost") === 0
            || rest.indexOf("[::1]") === 0
    }

    function separator() {
        return { separator: true }
    }

    // ---- Album (AlbumView header) -------------------------------------------
    function album(ctx) {
        var c = ctx || {}
        var loading = c.loading === true
        var hasTracks = !loading && Number(c.trackCount || 0) > 0
        var emptyReason = loading ? qsTr("Album details are still loading.")
                                  : qsTr("This album has no tracks to play.")
        var pinned = c.isPinned === true
        var offlineActive = c.offlineActive === true
        var offlinePaused = c.offlinePaused === true
        var localMbid = isLocalId(c.mbid)
        var actions = [
            { id: "album_play_all", label: qsTr("Play All"), enabled: hasTracks, reason: emptyReason },
            { id: "album_shuffle", label: qsTr("Shuffle"), enabled: hasTracks, reason: emptyReason },
            { id: "album_play_next", label: qsTr("Play Next"), enabled: hasTracks, reason: emptyReason },
            { id: "album_add_queue", label: qsTr("Add All to Queue"), enabled: hasTracks, reason: emptyReason },
            separator(),
            {
                id: "album_offline",
                label: pinned ? qsTr("Remove Offline Download") : qsTr("Download Album Offline"),
                enabled: hasTracks && !offlineActive && !offlinePaused,
                reason: offlineActive ? qsTr("A download is already running for this album.")
                                      : (offlinePaused ? qsTr("A download is paused for this album. Resume or cancel it first.") : emptyReason),
                destructive: pinned
            },
            {
                id: "album_choose_source",
                label: qsTr("Choose Source…"),
                enabled: hasTracks && !localMbid,
                reason: localMbid ? qsTr("Local files have no release sources.")
                                  : (pinned ? qsTr("Already offline; inspect the source list.")
                                            : (offlineActive ? qsTr("Download running; sources shown for reference.")
                                                             : (offlinePaused ? qsTr("Download paused; sources shown for reference.") : emptyReason)))
            },
            {
                id: "album_cancel_download",
                label: qsTr("Cancel Download"),
                enabled: offlineActive || offlinePaused,
                reason: qsTr("No download is running for this album."),
                destructive: true
            },
            {
                id: "album_resume_download",
                label: qsTr("Resume Download"),
                enabled: offlinePaused,
                reason: qsTr("No paused download for this album.")
            },
            {
                id: "album_radio",
                label: qsTr("Start Radio"),
                enabled: !loading && (String(c.artistMbid || "").length > 0 || String(c.artistName || "").length > 0),
                reason: qsTr("This album has no artist to seed radio from.")
            },
            separator(),
            {
                id: "album_go_artist",
                label: qsTr("Go to Artist"),
                enabled: !loading && String(c.artistMbid || "").length > 0,
                reason: qsTr("This album has no artist link.")
            },
            separator(),
            {
                id: "album_copy_title",
                label: qsTr("Copy Album Title"),
                enabled: !loading && String(c.title || "").length > 0,
                reason: qsTr("Album details are still loading.")
            },
            {
                id: "album_copy_mbid",
                label: qsTr("Copy MusicBrainz ID"),
                enabled: !loading && String(c.mbid || "").length > 0 && !localMbid,
                reason: localMbid ? qsTr("This release comes from local file tags and has no MusicBrainz ID.")
                                  : qsTr("Album details are still loading.")
            }
        ]
        return actions
    }

    // ---- Artist (ArtistView header) -----------------------------------------
    function artist(ctx) {
        var c = ctx || {}
        var loading = c.loading === true
        var hasTracks = !loading && c.hasTracks === true
        var emptyReason = loading ? qsTr("Artist details are still loading.")
                                  : qsTr("No popular tracks for this artist yet.")
        var localMbid = isLocalId(c.mbid)
        return [
            { id: "artist_play_top", label: qsTr("Play Top Tracks"), enabled: hasTracks, reason: emptyReason },
            { id: "artist_shuffle_top", label: qsTr("Shuffle Top Tracks"), enabled: hasTracks, reason: emptyReason },
            { id: "artist_play_next", label: qsTr("Play Next"), enabled: hasTracks, reason: emptyReason },
            { id: "artist_add_queue", label: qsTr("Add Top Tracks to Queue"), enabled: hasTracks, reason: emptyReason },
            separator(),
            {
                id: "artist_radio",
                label: qsTr("Start Radio"),
                enabled: !loading && (String(c.mbid || "").length > 0 || String(c.name || "").length > 0),
                reason: qsTr("This artist cannot seed a radio station.")
            },
            separator(),
            {
                id: "artist_copy_name",
                label: qsTr("Copy Artist Name"),
                enabled: !loading && String(c.name || "").length > 0,
                reason: qsTr("Artist details are still loading.")
            },
            {
                id: "artist_copy_mbid",
                label: qsTr("Copy MusicBrainz ID"),
                enabled: !loading && String(c.mbid || "").length > 0 && !localMbid,
                reason: localMbid ? qsTr("This artist comes from local file tags and has no MusicBrainz ID.")
                                  : qsTr("Artist details are still loading.")
            }
        ]
    }

    // ---- Cards (SearchView, ArtistView discography/related) -----------------
    function albumCard(ctx) {
        var c = ctx || {}
        var loading = c.loading === true
        var localMbid = isLocalId(c.mbid)
        var recentKey = String(c.recentAlbumKey || "")
        var actions = [
            { id: "card_album_play", label: qsTr("Play All"), enabled: !loading && String(c.mbid || "").length > 0,
              reason: qsTr("Album details are still loading.") },
            { id: "card_album_shuffle", label: qsTr("Shuffle"), enabled: !loading && String(c.mbid || "").length > 0,
              reason: qsTr("Album details are still loading.") },
            { id: "card_album_offline", label: qsTr("Download Album Offline"),
              enabled: !loading && String(c.mbid || "").length > 0,
              reason: qsTr("Album details are still loading.") },
            { id: "card_album_sources", label: qsTr("Download Album from Source…"),
              enabled: !loading && String(c.mbid || "").length > 0 && !isLocalId(c.mbid),
              reason: isLocalId(c.mbid) ? qsTr("Local files have no release sources.")
                                        : qsTr("Album details are still loading.") },
            separator(),
            { id: "card_album_go", label: qsTr("Go to Album"), enabled: !loading && String(c.mbid || "").length > 0,
              reason: qsTr("This result has no album link.") },
            { id: "card_album_copy_title", label: qsTr("Copy Album Title"),
              enabled: !loading && String(c.title || "").length > 0,
              reason: qsTr("Album details are still loading.") },
            { id: "card_album_copy_mbid", label: qsTr("Copy MusicBrainz ID"),
              enabled: !loading && String(c.mbid || "").length > 0 && !localMbid,
              reason: localMbid ? qsTr("This release comes from local file tags and has no MusicBrainz ID.")
                                : qsTr("Album details are still loading.") }
        ]
        if (recentKey.length > 0) {
            actions.push(separator())
            actions.push({ id: "card_album_recent_remove", label: qsTr("Remove from Recently Played"),
                           enabled: true })
        }
        return actions
    }

    function artistCard(ctx) {
        var c = ctx || {}
        var loading = c.loading === true
        var localMbid = isLocalId(c.mbid)
        return [
            { id: "card_artist_radio", label: qsTr("Start Radio"),
              enabled: !loading && String(c.name || "").length > 0,
              reason: qsTr("This artist cannot seed a radio station.") },
            { id: "card_artist_go", label: qsTr("Go to Artist"),
              enabled: !loading && String(c.mbid || "").length > 0,
              reason: qsTr("This result has no artist link.") },
            separator(),
            { id: "card_artist_copy_name", label: qsTr("Copy Artist Name"),
              enabled: !loading && String(c.name || "").length > 0,
              reason: qsTr("Artist details are still loading.") },
            { id: "card_artist_copy_mbid", label: qsTr("Copy MusicBrainz ID"),
              enabled: !loading && String(c.mbid || "").length > 0 && !localMbid,
              reason: localMbid ? qsTr("This artist comes from local file tags and has no MusicBrainz ID.")
                                : qsTr("Artist details are still loading.") }
        ]
    }

    // Top-result hero: entity-dependent.
    function hero(ctx) {
        var c = ctx || {}
        var entity = String(c.entityType || "")
        if (entity === "album") {
            return albumCard({ mbid: c.id, title: c.title, artistName: c.subtitle, loading: c.loading })
        }
        if (entity === "artist") {
            return artistCard({ mbid: c.id, name: c.title, loading: c.loading })
        }
        return [
            { id: "hero_go_album", label: qsTr("Go to Album"),
              enabled: String(c.albumMbid || "").length > 0, reason: qsTr("This result has no album link.") },
            { id: "hero_go_artist", label: qsTr("Go to Artist"),
              enabled: String(c.artistMbid || "").length > 0, reason: qsTr("This result has no artist link.") }
        ]
    }

    // ---- Queue ---------------------------------------------------------------
    function queueManual(ctx) {
        var c = ctx || {}
        var index = Number(c.index || 0)
        var count = Number(c.count || 0)
        var track = c.track || null
        var hasTrack = !!track && (String(track.title || "").length > 0 || String(track.track_key || "").length > 0)
        var pinned = c.isPinned === true
        var partyActive = c.partyActive === true
        return [
            { id: "queue_play_now", label: qsTr("Play Now"), enabled: !partyActive,
              reason: qsTr("The party host controls playback.") },
            { id: "queue_move_top", label: qsTr("Move to Top"), enabled: index > 0,
              reason: qsTr("Already at the top of the queue.") },
            { id: "queue_move_up", label: qsTr("Move Up"), enabled: index > 0,
              reason: qsTr("Already at the top of the queue.") },
            { id: "queue_move_down", label: qsTr("Move Down"), enabled: index + 1 < count,
              reason: qsTr("Already at the end of the queue.") },
            { id: "queue_remove", label: qsTr("Remove from Queue"), enabled: true, destructive: true },
            separator(),
            { id: "queue_offline", label: pinned ? qsTr("Remove Offline Download") : qsTr("Download for Offline"),
              enabled: hasTrack, reason: qsTr("This queue entry has no track details."), destructive: pinned },
            { id: "queue_copy", label: qsTr("Copy Track Info"), enabled: hasTrack,
              reason: qsTr("This queue entry has no track details.") }
        ]
    }

    function queueUpNext(ctx) {
        var c = ctx || {}
        var track = c.track || null
        var hasTrack = !!track && (String(track.title || "").length > 0 || String(track.track_key || "").length > 0)
        return [
            { id: "queue_play_now", label: qsTr("Play Now"), enabled: true },
            separator(),
            { id: "queue_offline", label: qsTr("Download for Offline"), enabled: hasTrack,
              reason: qsTr("This queue entry has no track details.") },
            { id: "queue_copy", label: qsTr("Copy Track Info"), enabled: hasTrack,
              reason: qsTr("This queue entry has no track details.") }
        ]
    }

    // ---- Sources -------------------------------------------------------------
    function source(ctx) {
        var c = ctx || {}
        var cand = c.candidate || null
        var hasTarget = c.hasTargetTrack === true
        var candidateId = cand && cand.candidate_id ? String(cand.candidate_id) : ""
        var infoHash = cand && cand.info_hash ? String(cand.info_hash) : ""
        var infoHashV2 = cand && cand.info_hash_v2_hex ? String(cand.info_hash_v2_hex) : ""
        var streamUrl = cand && cand.stream_url ? String(cand.stream_url) : ""
        var debridStatus = cand && cand.debrid_status ? String(cand.debrid_status) : ""
        var notCached = debridStatus === "not_cached"
        var cloudStatus = cand && cand.debrid_cloud_status ? String(cand.debrid_cloud_status) : ""
        var cloudBusy = cloudStatus === "queued" || cloudStatus === "downloading"
        var canRequestPeer = c.sourceRequestsSupported === true
        var hasFileIndex = cand && cand.file_index !== undefined && cand.file_index !== null
        return [
            { id: "source_play", label: qsTr("Play This Source"), enabled: hasTarget && candidateId.length > 0,
              reason: qsTr("No track is waiting for a source.") },
            { id: "source_request_peer", label: qsTr("Ask a Source Peer…"),
              enabled: canRequestPeer && hasTarget && infoHash.length === 40 && hasFileIndex,
              reason: !canRequestPeer ? qsTr("Connect a peerpolisd 0.18.0 or newer daemon to ask a source peer.")
                    : (!hasTarget ? qsTr("No track is waiting for a source.")
                    : (infoHash.length !== 40 ? qsTr("Source requests need a v1 info hash.")
                    : qsTr("This source has no file index to request."))) },
            { id: "source_cache_debrid", label: qsTr("Cache on Debrid"),
              enabled: hasTarget && candidateId.length > 0 && infoHash.length === 40 && !cloudBusy && debridStatus !== "cached",
              reason: cloudBusy ? qsTr("This source is already being cached on Debrid.")
                                : (debridStatus === "cached" ? qsTr("This source is already cached.")
                                                             : qsTr("Select a track first.")) },
            { id: "source_offline", label: qsTr("Download Offline from This Source"),
              enabled: hasTarget && candidateId.length > 0 && !notCached,
              reason: notCached ? qsTr("This Debrid source is not cached yet — play it once or pick another source.")
                                : qsTr("No track is waiting for a source.") },
            separator(),
            { id: "source_copy_magnet", label: qsTr("Copy Magnet Link"), enabled: infoHash.length === 40,
              reason: qsTr("This source has no v1 info hash for a magnet link.") },
            { id: "source_copy_infohash", label: qsTr("Copy Info Hash"),
              enabled: infoHash.length > 0 || infoHashV2.length > 0,
              reason: qsTr("This source has no info hash.") },
            { id: "source_copy_stream_url", label: qsTr("Copy Stream URL"), enabled: shareableStreamUrl(streamUrl),
              reason: qsTr("This source has no shareable local stream URL.") },
            { id: "source_copy_details", label: qsTr("Copy Source Details"), enabled: candidateId.length > 0,
              reason: qsTr("Source selection expired. Refresh sources and try again.") }
        ]
    }
}
