-- UI Milestone 69.1: exact provider-id matching for migration.
--
-- YouTube video ids are the only provider identity the client stores. The
-- partial index keeps the lookup bounded without paying for rows that have no
-- YouTube origin.

CREATE INDEX IF NOT EXISTS idx_track_source_cache_youtube_video
    ON track_source_cache(youtube_video_id)
    WHERE youtube_video_id != '';
