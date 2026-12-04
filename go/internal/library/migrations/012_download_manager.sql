-- 012_download_manager.sql
-- UI Milestone 20: durable download attempts and per-track outcome snapshots.
-- Contains NO stream URLs, magnets, trackers, tokens, or signed links.
-- offline_pins remains the sole source of truth for files/offline playback.

CREATE TABLE IF NOT EXISTS download_sessions (
    session_id           TEXT PRIMARY KEY,
    scope_type           TEXT NOT NULL
                         CHECK (scope_type IN ('track','album','playlist','liked')),
    scope_id             TEXT NOT NULL DEFAULT '',
    scope_key            TEXT NOT NULL,
    kind                 TEXT NOT NULL DEFAULT 'album'
                         CHECK (kind IN ('album','playlist','liked','track')),
    title                TEXT NOT NULL DEFAULT '',
    subtitle             TEXT NOT NULL DEFAULT '',
    album_mbid           TEXT NOT NULL DEFAULT '',
    artist_name          TEXT NOT NULL DEFAULT '',
    source_kind          TEXT NOT NULL DEFAULT 'user'
                         CHECK (source_kind IN ('user','cloud','legacy')),
    state                TEXT NOT NULL DEFAULT 'active'
                         CHECK (state IN ('active','paused','completed','partial',
                                          'canceled','failed','interrupted')),
    source_tier          INTEGER NOT NULL DEFAULT 0,
    source_visibility    TEXT NOT NULL DEFAULT '',
    source_provider_name TEXT NOT NULL DEFAULT '',
    source_release_title TEXT NOT NULL DEFAULT '',
    source_codec         TEXT NOT NULL DEFAULT '',
    source_quality       TEXT NOT NULL DEFAULT '',
    mixed_sources        INTEGER NOT NULL DEFAULT 0,
    attempt_count        INTEGER NOT NULL DEFAULT 1,
    cloud_job_id         TEXT NOT NULL DEFAULT '',
    total_tracks         INTEGER NOT NULL DEFAULT 0,
    completed_tracks     INTEGER NOT NULL DEFAULT 0,
    failed_tracks        INTEGER NOT NULL DEFAULT 0,
    canceled_tracks      INTEGER NOT NULL DEFAULT 0,
    unmatched_tracks     INTEGER NOT NULL DEFAULT 0,
    pending_tracks       INTEGER NOT NULL DEFAULT 0,
    bytes_done           INTEGER NOT NULL DEFAULT 0,
    bytes_total          INTEGER NOT NULL DEFAULT 0,
    offline_dir          TEXT NOT NULL DEFAULT '',
    error_code           TEXT NOT NULL DEFAULT '',
    error_text           TEXT NOT NULL DEFAULT '',
    verification_state   TEXT NOT NULL DEFAULT 'unverified'
                         CHECK (verification_state IN
                                ('unverified','verified','missing','partial')),
    missing_count        INTEGER NOT NULL DEFAULT 0,
    verified_at          INTEGER NOT NULL DEFAULT 0,
    transfer_ids_json    TEXT NOT NULL DEFAULT '[]',
    started_at           INTEGER NOT NULL DEFAULT 0,
    finished_at          INTEGER NOT NULL DEFAULT 0,
    updated_at           INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_download_sessions_state_updated
    ON download_sessions(state, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_download_sessions_scope
    ON download_sessions(scope_type, scope_id, finished_at DESC);
CREATE INDEX IF NOT EXISTS idx_download_sessions_album
    ON download_sessions(album_mbid, finished_at DESC);
CREATE INDEX IF NOT EXISTS idx_download_sessions_key
    ON download_sessions(scope_key, state);
CREATE UNIQUE INDEX IF NOT EXISTS uq_download_sessions_active_scope
    ON download_sessions(scope_key) WHERE state IN ('active','paused');

CREATE TABLE IF NOT EXISTS download_session_tracks (
    session_id           TEXT NOT NULL
                         REFERENCES download_sessions(session_id) ON DELETE CASCADE,
    ordinal              INTEGER NOT NULL,
    track_key            TEXT NOT NULL,
    recording_mbid       TEXT NOT NULL DEFAULT '',
    title                TEXT NOT NULL DEFAULT '',
    artist_name          TEXT NOT NULL DEFAULT '',
    album_title          TEXT NOT NULL DEFAULT '',
    duration_ms          INTEGER NOT NULL DEFAULT 0,
    state                TEXT NOT NULL DEFAULT 'pending'
                         CHECK (state IN ('pending','downloading','pinned','failed',
                                          'canceled','unmatched','skipped','paused')),
    percent              INTEGER NOT NULL DEFAULT -1,
    bytes_done           INTEGER NOT NULL DEFAULT 0,
    bytes_total          INTEGER NOT NULL DEFAULT 0,
    error_code           TEXT NOT NULL DEFAULT '',
    error_text           TEXT NOT NULL DEFAULT '',
    local_path           TEXT NOT NULL DEFAULT '',
    file_size            INTEGER NOT NULL DEFAULT 0,
    file_mtime           INTEGER NOT NULL DEFAULT 0,
    verification_state   TEXT NOT NULL DEFAULT 'unverified'
                         CHECK (verification_state IN
                                ('unverified','verified','missing','size_mismatch',
                                 'mtime_changed','outside_offline_dir','unreadable')),
    source_tier          INTEGER NOT NULL DEFAULT 0,
    source_label         TEXT NOT NULL DEFAULT '',
    updated_at           INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (session_id, track_key)
);

CREATE INDEX IF NOT EXISTS idx_download_session_tracks_session
    ON download_session_tracks(session_id, ordinal);
