-- 021_playback_state.sql
-- UI Milestone 56: playback session persistence (queue, shuffle order, repeat mode,
-- current track, playhead) so the player reopens exactly as it was left.
--
-- Privacy contract: this table family holds ONLY the nine allowlisted display fields
-- of each queue element (track_key, recording_mbid, title, artist_name, artist_mbid,
-- album_title, album_mbid, duration_ms, cover_path). It stores no stream URL, signed
-- URL, magnet, tracker list, provider token, account identity, search query, group id,
-- share path, torrent hash or candidate id. cover_path is a device-local filesystem
-- path used only to render artwork; nothing in these tables is ever sent to
-- peerpolisd, to a peer or to a metadata provider. Ordering state is stored as indices
-- into the stored context array so the session is self-contained and cannot reference
-- a different queue.
--
-- Caps and trimming live in Go (library.PlaybackStateMaxContextTracks = 2000,
-- library.PlaybackStateMaxManualQueue = 500, library.PlaybackStateMaxAgeSec = 30 days).
-- A session older than the cap is ignored and deleted on read.

CREATE TABLE IF NOT EXISTS playback_state (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    schema_version  INTEGER NOT NULL,
    saved_at_unix   INTEGER NOT NULL,
    queue_kind      TEXT NOT NULL DEFAULT 'context',
    shuffle         INTEGER NOT NULL DEFAULT 0 CHECK (shuffle IN (0, 1)),
    repeat_mode     TEXT NOT NULL DEFAULT 'off'
                        CHECK (repeat_mode IN ('off', 'all', 'one')),
    order_cursor    INTEGER NOT NULL DEFAULT -1,
    current_index   INTEGER NOT NULL DEFAULT -1,
    position_ms     INTEGER NOT NULL DEFAULT 0,
    tracks_hash     TEXT NOT NULL DEFAULT '',
    context_count   INTEGER NOT NULL DEFAULT 0,
    manual_count    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS playback_state_order (
    order_index   INTEGER PRIMARY KEY,
    context_index INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS playback_state_tracks (
    list_kind  TEXT NOT NULL CHECK (list_kind IN ('context', 'manual')),
    position   INTEGER NOT NULL,
    track_json TEXT NOT NULL,
    PRIMARY KEY (list_kind, position)
);
