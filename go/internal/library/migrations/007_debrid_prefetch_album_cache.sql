-- 007_debrid_prefetch_album_cache.sql
-- UI Milestone 11: Debrid availability cache and durable album auto-cache queue.
-- Prefetch state is intentionally NOT persisted (ephemeral, TTL-bound, privacy surface).

CREATE TABLE IF NOT EXISTS debrid_availability (
    provider_id TEXT    NOT NULL,
    info_hash   TEXT    NOT NULL,
    file_index  INTEGER NOT NULL DEFAULT -1,
    available   INTEGER NOT NULL DEFAULT 0,
    size_bytes  INTEGER NOT NULL DEFAULT 0,
    checked_at  INTEGER NOT NULL DEFAULT 0,
    expires_at  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (provider_id, info_hash, file_index)
);

CREATE INDEX IF NOT EXISTS idx_debrid_availability_expires
    ON debrid_availability(expires_at);

CREATE TABLE IF NOT EXISTS album_cache_jobs (
    album_key        TEXT PRIMARY KEY,
    album_mbid       TEXT NOT NULL DEFAULT '',
    artist_name      TEXT NOT NULL DEFAULT '',
    album_title      TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL DEFAULT 'queued'
                     CHECK (state IN ('queued', 'running', 'done', 'error', 'canceled')),
    total_tracks     INTEGER NOT NULL DEFAULT 0,
    completed_tracks INTEGER NOT NULL DEFAULT 0,
    failed_tracks    INTEGER NOT NULL DEFAULT 0,
    bytes_done       INTEGER NOT NULL DEFAULT 0,
    bytes_total      INTEGER NOT NULL DEFAULT 0,
    enqueued_at      INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL DEFAULT 0,
    expires_at       INTEGER NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_album_cache_jobs_state
    ON album_cache_jobs(state, enqueued_at);

CREATE TABLE IF NOT EXISTS album_cache_tracks (
    album_key  TEXT NOT NULL REFERENCES album_cache_jobs(album_key) ON DELETE CASCADE,
    track_key  TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    artist     TEXT NOT NULL DEFAULT '',
    track_no   INTEGER NOT NULL DEFAULT 0,
    state      TEXT NOT NULL DEFAULT 'queued'
               CHECK (state IN ('queued', 'warming', 'warmed', 'skipped_pinned',
                                'error', 'canceled')),
    bytes_done  INTEGER NOT NULL DEFAULT 0,
    bytes_total INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (album_key, track_key)
);

CREATE INDEX IF NOT EXISTS idx_album_cache_tracks_state
    ON album_cache_tracks(state, album_key);

CREATE INDEX IF NOT EXISTS idx_album_cache_tracks_track_key
    ON album_cache_tracks(track_key, state);
