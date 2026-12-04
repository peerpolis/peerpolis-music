-- 013_album_cache_source.sql
-- UI Milestone 21: playback source identity and job origin for the durable album auto-cache queue.
-- The hint is additive metadata on the existing job row (no table rebuild, no CHECK changes) and
-- lives exactly as long as the job (24 h done sweep / 7-day expiry). It deliberately contains NO
-- stream URLs, magnets, trackers, tokens, signed links, or filesystem paths: only content hashes
-- (v1/v2), pieces root, group id, visibility, tier and release title.

ALTER TABLE album_cache_jobs ADD COLUMN origin TEXT NOT NULL DEFAULT 'auto';

ALTER TABLE album_cache_jobs ADD COLUMN source_info_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_info_hash_v2 TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_pieces_root TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_group_id TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_visibility TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_tier INTEGER NOT NULL DEFAULT 0;
ALTER TABLE album_cache_jobs ADD COLUMN source_release TEXT NOT NULL DEFAULT '';
ALTER TABLE album_cache_jobs ADD COLUMN source_mixed INTEGER NOT NULL DEFAULT 0;
