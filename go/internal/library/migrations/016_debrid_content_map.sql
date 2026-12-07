-- 016_debrid_content_map.sql
-- UI Milestone 32: durable album <-> Debrid content mapping.
--
-- Privacy contract: these tables store NO tokens, signed URLs, HTTP headers,
-- magnets, trackers, provider response bodies, provider account data or local
-- filesystem paths. They store only catalog identity, content hashes, the
-- provider's opaque torrent id, torrent-relative file paths and torrent file
-- indexes. The mapping is client-local and is never sent to peerpolisd or to a
-- peer; only the provider receives the info hash when the user opts into
-- warming its cache.

CREATE TABLE IF NOT EXISTS debrid_content_map (
    map_id            TEXT PRIMARY KEY,
    album_key         TEXT NOT NULL,                 -- CanonicalAlbumKey (MBID or album:<artist>|<title>)
    album_mbid        TEXT NOT NULL DEFAULT '',
    album_title       TEXT NOT NULL DEFAULT '',
    artist_name       TEXT NOT NULL DEFAULT '',
    release_title     TEXT NOT NULL DEFAULT '',
    provider_id       TEXT NOT NULL,
    info_hash         TEXT NOT NULL,                 -- v1, 40 hex, lower-case
    info_hash_v2      TEXT NOT NULL DEFAULT '',
    remote_torrent_id TEXT NOT NULL DEFAULT '',      -- provider-opaque reference
    job_id            TEXT NOT NULL DEFAULT '',      -- debrid_cloud_jobs.job_id when one exists
    source_download_id TEXT NOT NULL DEFAULT '',     -- local download_sessions.download_id provenance
    state             TEXT NOT NULL DEFAULT 'mapped'
                      CHECK (state IN ('mapped', 'pending', 'submitted', 'cached',
                                       'failed', 'stale', 'canceled')),
    error_code        TEXT NOT NULL DEFAULT '',
    attempts          INTEGER NOT NULL DEFAULT 0,
    next_attempt_at   INTEGER NOT NULL DEFAULT 0,
    checked_at        INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL DEFAULT 0,
    UNIQUE (provider_id, info_hash, album_key)
);

CREATE INDEX IF NOT EXISTS idx_debrid_content_map_album
    ON debrid_content_map(album_key, state, checked_at);
CREATE INDEX IF NOT EXISTS idx_debrid_content_map_hash
    ON debrid_content_map(provider_id, info_hash);
CREATE INDEX IF NOT EXISTS idx_debrid_content_map_due
    ON debrid_content_map(state, next_attempt_at);
CREATE INDEX IF NOT EXISTS idx_debrid_content_map_job
    ON debrid_content_map(job_id);

CREATE TABLE IF NOT EXISTS debrid_content_files (
    map_id         TEXT NOT NULL
                   REFERENCES debrid_content_map(map_id) ON DELETE CASCADE,
    track_key      TEXT NOT NULL,                    -- CanonicalTrackKey (recording MBID or track:<artist>|<title>)
    recording_mbid TEXT NOT NULL DEFAULT '',
    title          TEXT NOT NULL DEFAULT '',
    artist_name    TEXT NOT NULL DEFAULT '',
    album_title    TEXT NOT NULL DEFAULT '',
    disc_number    INTEGER NOT NULL DEFAULT 0,
    track_number   INTEGER NOT NULL DEFAULT 0,
    file_index     INTEGER NOT NULL DEFAULT -1,      -- torrent file index; -1 = unknown
    file_path      TEXT NOT NULL DEFAULT '',         -- torrent-relative path or basename; never a local path
    size_bytes     INTEGER NOT NULL DEFAULT 0,
    state          TEXT NOT NULL DEFAULT 'mapped'
                   CHECK (state IN ('mapped', 'matched', 'unmatched')),
    updated_at     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (map_id, track_key)
);

CREATE INDEX IF NOT EXISTS idx_debrid_content_files_track
    ON debrid_content_files(track_key, state);

-- Additive job columns: origin drives queue fairness, album_key joins the
-- mapping and pins, mapping_id links a job to the album row that requested it.
-- SQLite allows CHECK on ADD COLUMN; existing rows take the constant default.
ALTER TABLE debrid_cloud_jobs ADD COLUMN origin TEXT NOT NULL DEFAULT 'user'
    CHECK (origin IN ('user', 'playback_auto', 'local_warm'));
ALTER TABLE debrid_cloud_jobs ADD COLUMN album_key TEXT NOT NULL DEFAULT '';
ALTER TABLE debrid_cloud_jobs ADD COLUMN mapping_id TEXT NOT NULL DEFAULT '';
