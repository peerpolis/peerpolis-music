-- 020_discography_mappings.sql
-- UI Milestone 54: Persists artist discography batch mappings and per-album links
-- between a multi-album torrent/release and discovered catalog albums.

CREATE TABLE IF NOT EXISTS discography_batches (
    batch_id        TEXT PRIMARY KEY,
    info_hash       TEXT NOT NULL DEFAULT '',
    info_hash_v2    TEXT NOT NULL DEFAULT '',
    source_key      TEXT NOT NULL DEFAULT '',
    release_title   TEXT NOT NULL DEFAULT '',
    artist_mbid     TEXT NOT NULL DEFAULT '',
    artist_name     TEXT NOT NULL DEFAULT '',
    download_scope  TEXT NOT NULL DEFAULT 'current_album',
    total_clusters  INTEGER NOT NULL DEFAULT 0,
    mapped_albums   INTEGER NOT NULL DEFAULT 0,
    mapped_tracks   INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'mapped',
    created_at_unix INTEGER NOT NULL DEFAULT 0,
    updated_at_unix INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_discography_batches_info_hash
    ON discography_batches(info_hash, updated_at_unix DESC);

CREATE INDEX IF NOT EXISTS idx_discography_batches_artist
    ON discography_batches(artist_mbid, updated_at_unix DESC);

CREATE TABLE IF NOT EXISTS discography_album_links (
    batch_id        TEXT NOT NULL,
    album_mbid      TEXT NOT NULL DEFAULT '',
    album_key       TEXT NOT NULL DEFAULT '',
    album_title     TEXT NOT NULL DEFAULT '',
    artist_mbid     TEXT NOT NULL DEFAULT '',
    artist_name     TEXT NOT NULL DEFAULT '',
    matched_folder  TEXT NOT NULL DEFAULT '',
    matched_tracks  INTEGER NOT NULL DEFAULT 0,
    total_tracks    INTEGER NOT NULL DEFAULT 0,
    download_id     TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL DEFAULT 'mapped',
    updated_at_unix INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (batch_id, album_key)
);

CREATE INDEX IF NOT EXISTS idx_discography_album_links_album_mbid
    ON discography_album_links(album_mbid, updated_at_unix DESC);

CREATE INDEX IF NOT EXISTS idx_discography_album_links_album_key
    ON discography_album_links(album_key, updated_at_unix DESC);
