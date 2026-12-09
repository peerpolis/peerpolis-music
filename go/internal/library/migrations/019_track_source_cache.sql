-- 019_track_source_cache.sql
-- UI Milestone 50: Unified Track Source Cache.
-- Maps individual tracks to already-resolved stable source locators learned
-- from multi-track containers (YouTube Music official playlists/albums,
-- Archive.org items, Debrid cached torrents, BitTorrent releases, and PeerPolis
-- groups) so switching tracks avoids redundant provider searches.
--
-- Security: contains ONLY stable opaque identifiers (video_id, album_id,
-- archive_identifier, archive_file_name, info_hash, file_index, group_id) and
-- static audio quality fields. Signed CDN URLs, Debrid API tokens, magnets,
-- tracker URLs, cookies, and auth headers are NEVER persisted.

CREATE TABLE IF NOT EXISTS track_source_cache (
    track_key              TEXT NOT NULL,
    norm_key               TEXT NOT NULL DEFAULT '',
    recording_mbid         TEXT NOT NULL DEFAULT '',
    album_key              TEXT NOT NULL DEFAULT '',
    album_mbid             TEXT NOT NULL DEFAULT '',
    source_kind            TEXT NOT NULL,
    source_key             TEXT NOT NULL,
    provider_id            TEXT NOT NULL DEFAULT '',
    provider_kind          TEXT NOT NULL DEFAULT '',
    provider_name          TEXT NOT NULL DEFAULT '',
    delivery               TEXT NOT NULL DEFAULT '',
    tier                   INTEGER NOT NULL DEFAULT 4,
    visibility             TEXT NOT NULL DEFAULT '',
    group_id               TEXT NOT NULL DEFAULT '',
    group_name             TEXT NOT NULL DEFAULT '',
    youtube_video_id       TEXT NOT NULL DEFAULT '',
    youtube_album_id       TEXT NOT NULL DEFAULT '',
    youtube_video_type     TEXT NOT NULL DEFAULT '',
    youtube_official_album INTEGER NOT NULL DEFAULT 0,
    archive_identifier     TEXT NOT NULL DEFAULT '',
    archive_file_name      TEXT NOT NULL DEFAULT '',
    archive_transport      TEXT NOT NULL DEFAULT '',
    archive_seedable       INTEGER NOT NULL DEFAULT 0,
    info_hash              TEXT NOT NULL DEFAULT '',
    info_hash_v2           TEXT NOT NULL DEFAULT '',
    pieces_root            TEXT NOT NULL DEFAULT '',
    file_index             INTEGER NOT NULL DEFAULT -1,
    file_name              TEXT NOT NULL DEFAULT '',
    release_title          TEXT NOT NULL DEFAULT '',
    debrid_provider_id     TEXT NOT NULL DEFAULT '',
    debrid_provider_name   TEXT NOT NULL DEFAULT '',
    debrid_provider_kind   TEXT NOT NULL DEFAULT '',
    codec                  TEXT NOT NULL DEFAULT '',
    mime_type              TEXT NOT NULL DEFAULT '',
    bitrate_kbps           INTEGER NOT NULL DEFAULT 0,
    sample_rate_hz         INTEGER NOT NULL DEFAULT 0,
    bit_depth              INTEGER NOT NULL DEFAULT 0,
    channels               INTEGER NOT NULL DEFAULT 0,
    quality_probed         INTEGER NOT NULL DEFAULT 0,
    size_bytes             INTEGER NOT NULL DEFAULT 0,
    seeders                INTEGER NOT NULL DEFAULT 0,
    score                  REAL NOT NULL DEFAULT 0,
    created_at             INTEGER NOT NULL DEFAULT 0,
    updated_at             INTEGER NOT NULL DEFAULT 0,
    last_used_at           INTEGER NOT NULL DEFAULT 0,
    expires_at             INTEGER NOT NULL DEFAULT 0,
    fail_count             INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (track_key, source_key)
);

CREATE INDEX IF NOT EXISTS idx_track_source_cache_mbid
    ON track_source_cache(recording_mbid)
    WHERE recording_mbid != '';

CREATE INDEX IF NOT EXISTS idx_track_source_cache_norm
    ON track_source_cache(norm_key)
    WHERE norm_key != '';

CREATE INDEX IF NOT EXISTS idx_track_source_cache_album
    ON track_source_cache(album_mbid, album_key);

CREATE INDEX IF NOT EXISTS idx_track_source_cache_expires
    ON track_source_cache(expires_at);

CREATE INDEX IF NOT EXISTS idx_track_source_cache_lru
    ON track_source_cache(last_used_at);
