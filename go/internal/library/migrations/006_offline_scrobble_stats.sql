CREATE TABLE IF NOT EXISTS offline_pins (
    pin_id         TEXT PRIMARY KEY,
    scope_type     TEXT NOT NULL CHECK (scope_type IN ('track', 'album', 'playlist', 'liked')),
    scope_id       TEXT NOT NULL DEFAULT '',
    track_key      TEXT NOT NULL,
    recording_mbid TEXT NOT NULL DEFAULT '',
    title          TEXT NOT NULL DEFAULT '',
    artist         TEXT NOT NULL DEFAULT '',
    album          TEXT NOT NULL DEFAULT '',
    group_id       TEXT NOT NULL DEFAULT '',
    pieces_root    TEXT NOT NULL DEFAULT '',
    local_path     TEXT NOT NULL DEFAULT '',
    size_bytes     INTEGER NOT NULL DEFAULT 0,
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'downloading', 'pinned', 'error')),
    last_error     TEXT NOT NULL DEFAULT '',
    pinned_at      INTEGER NOT NULL DEFAULT 0,
    UNIQUE(scope_type, scope_id, track_key)
);

CREATE INDEX IF NOT EXISTS idx_offline_pins_scope
    ON offline_pins(scope_type, scope_id);

CREATE INDEX IF NOT EXISTS idx_offline_pins_track_key
    ON offline_pins(track_key, status);

CREATE INDEX IF NOT EXISTS idx_offline_pins_mbid
    ON offline_pins(recording_mbid, status);

CREATE INDEX IF NOT EXISTS idx_offline_pins_local_path
    ON offline_pins(local_path);

CREATE TABLE IF NOT EXISTS scrobble_queue (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    provider       TEXT NOT NULL CHECK (provider IN ('listenbrainz', 'lastfm')),
    recording_mbid TEXT NOT NULL DEFAULT '',
    artist         TEXT NOT NULL,
    track          TEXT NOT NULL,
    album          TEXT NOT NULL DEFAULT '',
    duration_ms    INTEGER NOT NULL DEFAULT 0,
    listened_at    INTEGER NOT NULL,
    attempts       INTEGER NOT NULL DEFAULT 0,
    next_retry_at  INTEGER NOT NULL DEFAULT 0,
    last_error     TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed'))
);

CREATE INDEX IF NOT EXISTS idx_scrobble_queue_status_retry
    ON scrobble_queue(status, next_retry_at);

CREATE INDEX IF NOT EXISTS idx_play_history_played_at_artist
    ON play_history(played_at_unix, artist_name);

CREATE INDEX IF NOT EXISTS idx_play_history_played_at_album
    ON play_history(played_at_unix, album_title);
