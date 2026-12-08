-- 018_youtube_source.sql
-- UI Milestone 38: client metadata for Core M20.3 YouTube Music download jobs,
-- parent session/album attribution, and YouTube source identity persistence on
-- durable album auto-cache jobs.
--
-- Contains ONLY YouTube video/album IDs, PinKind, title/artist/album labels,
-- and content IDs. Stream URLs, cookies, headers, and filesystem secrets are
-- never persisted.

CREATE TABLE IF NOT EXISTS youtube_job_meta (
    job_id            TEXT PRIMARY KEY,
    target_kind       TEXT NOT NULL DEFAULT 'track',
    video_id          TEXT NOT NULL DEFAULT '',
    album_id          TEXT NOT NULL DEFAULT '',
    parent_album_mbid TEXT NOT NULL DEFAULT '',
    parent_album_key  TEXT NOT NULL DEFAULT '',
    parent_session_id TEXT NOT NULL DEFAULT '',
    pin_kind          TEXT NOT NULL DEFAULT 'deliberate',
    title             TEXT NOT NULL DEFAULT '',
    artist_name       TEXT NOT NULL DEFAULT '',
    album_title       TEXT NOT NULL DEFAULT '',
    scope_type        TEXT NOT NULL DEFAULT '',
    scope_id          TEXT NOT NULL DEFAULT '',
    track_key         TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_youtube_job_meta_album
    ON youtube_job_meta(parent_album_mbid, parent_album_key);

CREATE INDEX IF NOT EXISTS idx_youtube_job_meta_session
    ON youtube_job_meta(parent_session_id);

ALTER TABLE album_cache_jobs ADD COLUMN source_provider_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_external_id TEXT NOT NULL DEFAULT '';
