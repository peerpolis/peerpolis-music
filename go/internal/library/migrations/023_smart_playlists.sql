-- 023_smart_playlists.sql
-- UI Milestone 65: smart playlist rules, playlist folders and the materialized
-- rule inputs (genre set, release year, personal rating).
--
-- Additive only: no existing table is rebuilt and no existing row is rewritten.
-- `playlists.kind` defaults to 'static', so every playlist created before this
-- migration keeps its exact behaviour.

CREATE TABLE IF NOT EXISTS playlist_folders (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    parent_id       TEXT REFERENCES playlist_folders(id) ON DELETE SET NULL,
    position        INTEGER NOT NULL DEFAULT 0,
    created_at_unix INTEGER NOT NULL,
    updated_at_unix INTEGER NOT NULL
);

-- Case-insensitive unique name inside one parent; root folders (NULL parent)
-- collapse to '' so two root folders cannot share a name.
CREATE UNIQUE INDEX IF NOT EXISTS idx_playlist_folders_name
    ON playlist_folders(COALESCE(parent_id, ''), lower(name));
CREATE INDEX IF NOT EXISTS idx_playlist_folders_parent_pos
    ON playlist_folders(parent_id, position, name COLLATE NOCASE);

ALTER TABLE playlists ADD COLUMN kind TEXT NOT NULL DEFAULT 'static'
    CHECK (kind IN ('static', 'smart'));
ALTER TABLE playlists ADD COLUMN rules_json TEXT NOT NULL DEFAULT '';
ALTER TABLE playlists ADD COLUMN folder_id TEXT
    REFERENCES playlist_folders(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_playlists_kind_updated
    ON playlists(kind, updated_at_unix DESC);
CREATE INDEX IF NOT EXISTS idx_playlists_folder_name
    ON playlists(folder_id, name COLLATE NOCASE, created_at_unix);

-- The smart-playlist universe groups playlist_tracks by track_key.
CREATE INDEX IF NOT EXISTS idx_playlist_tracks_track_key
    ON playlist_tracks(track_key);
-- Per-track MAX(played_at_unix) for the last-played dimension.
CREATE INDEX IF NOT EXISTS idx_play_history_track_played
    ON play_history(track_key, played_at_unix DESC);
-- Offline availability in remote-daemon mode (the PK starts with scope_type).
CREATE INDEX IF NOT EXISTS idx_library_mirror_refs_track
    ON library_mirror_refs(track_key);

CREATE TABLE IF NOT EXISTS track_facets (
    track_key         TEXT PRIMARY KEY,
    year              INTEGER NOT NULL DEFAULT 0 CHECK (year BETWEEN 0 AND 3000),
    genre_source      TEXT NOT NULL DEFAULT '',
    year_source       TEXT NOT NULL DEFAULT '',
    refreshed_at_unix INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS track_genres (
    track_key     TEXT NOT NULL,
    genre_norm    TEXT NOT NULL,
    genre_display TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT 'cache',
    updated_at_unix INTEGER NOT NULL,
    PRIMARY KEY (track_key, genre_norm)
);

CREATE TABLE IF NOT EXISTS track_ratings (
    track_key       TEXT PRIMARY KEY,
    rating          INTEGER NOT NULL CHECK (rating BETWEEN 0 AND 5),
    updated_at_unix INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_track_facets_year  ON track_facets(year);
CREATE INDEX IF NOT EXISTS idx_track_genres_norm  ON track_genres(genre_norm, track_key);
CREATE INDEX IF NOT EXISTS idx_track_ratings_value ON track_ratings(rating);
