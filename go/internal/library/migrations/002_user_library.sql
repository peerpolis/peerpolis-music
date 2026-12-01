CREATE TABLE IF NOT EXISTS liked_songs (
    track_key         TEXT PRIMARY KEY,
    recording_mbid    TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL,
    artist_mbid       TEXT NOT NULL DEFAULT '',
    artist_name       TEXT NOT NULL,
    album_mbid        TEXT NOT NULL DEFAULT '',
    album_title       TEXT NOT NULL DEFAULT '',
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    cover_path        TEXT NOT NULL DEFAULT '',
    availability_tier TEXT NOT NULL DEFAULT 'unknown',
    metadata_json     TEXT NOT NULL DEFAULT '{}',
    liked_at_unix     INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_liked_songs_liked_at
    ON liked_songs(liked_at_unix DESC);

CREATE INDEX IF NOT EXISTS idx_liked_songs_mbid
    ON liked_songs(recording_mbid);

CREATE TABLE IF NOT EXISTS playlists (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    cover_path      TEXT NOT NULL DEFAULT '',
    created_at_unix INTEGER NOT NULL,
    updated_at_unix INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_playlists_updated_at
    ON playlists(updated_at_unix DESC);

CREATE TABLE IF NOT EXISTS playlist_tracks (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    playlist_id       TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    position          INTEGER NOT NULL,
    track_key         TEXT NOT NULL,
    recording_mbid    TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL,
    artist_mbid       TEXT NOT NULL DEFAULT '',
    artist_name       TEXT NOT NULL,
    album_mbid        TEXT NOT NULL DEFAULT '',
    album_title       TEXT NOT NULL DEFAULT '',
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    cover_path        TEXT NOT NULL DEFAULT '',
    availability_tier TEXT NOT NULL DEFAULT 'unknown',
    metadata_json     TEXT NOT NULL DEFAULT '{}',
    added_at_unix     INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_playlist_tracks_playlist_pos
    ON playlist_tracks(playlist_id, position ASC);

CREATE TABLE IF NOT EXISTS saved_albums (
    album_key        TEXT PRIMARY KEY,
    release_group_mbid TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL,
    artist_mbid      TEXT NOT NULL DEFAULT '',
    artist_name      TEXT NOT NULL,
    release_type     TEXT NOT NULL DEFAULT 'Album',
    release_date     TEXT NOT NULL DEFAULT '',
    cover_thumb_path TEXT NOT NULL DEFAULT '',
    accent_hex       TEXT NOT NULL DEFAULT '#1DB954',
    saved_at_unix    INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_saved_albums_saved_at
    ON saved_albums(saved_at_unix DESC);

CREATE TABLE IF NOT EXISTS followed_artists (
    artist_key        TEXT PRIMARY KEY,
    mbid              TEXT NOT NULL DEFAULT '',
    name              TEXT NOT NULL,
    disambiguation    TEXT NOT NULL DEFAULT '',
    country           TEXT NOT NULL DEFAULT '',
    avatar_local_path TEXT NOT NULL DEFAULT '',
    accent_hex        TEXT NOT NULL DEFAULT '#1DB954',
    followed_at_unix  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_followed_artists_followed_at
    ON followed_artists(followed_at_unix DESC);

CREATE TABLE IF NOT EXISTS play_history (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    track_key         TEXT NOT NULL,
    recording_mbid    TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL,
    artist_mbid       TEXT NOT NULL DEFAULT '',
    artist_name       TEXT NOT NULL,
    album_mbid        TEXT NOT NULL DEFAULT '',
    album_title       TEXT NOT NULL DEFAULT '',
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    cover_path        TEXT NOT NULL DEFAULT '',
    availability_tier TEXT NOT NULL DEFAULT 'unknown',
    source_group_id   TEXT NOT NULL DEFAULT '',
    swarm_visibility  TEXT NOT NULL DEFAULT '',
    metadata_json     TEXT NOT NULL DEFAULT '{}',
    played_at_unix    INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_play_history_played_at
    ON play_history(played_at_unix DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_play_history_track_key
    ON play_history(track_key);
