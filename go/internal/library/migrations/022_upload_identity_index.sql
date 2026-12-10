-- 022_upload_identity_index.sql
-- UI M61.1: bounded lookup of recently updated album auto-cache jobs for the
-- Transfers upload identity index. Additive index only; no columns, no backfill
-- and no behavior change. The index makes ListRecentSourceJobs a LIMITed query
-- instead of sorting the whole (self-pruning) table.

CREATE INDEX IF NOT EXISTS idx_album_cache_jobs_updated
    ON album_cache_jobs(updated_at DESC);
