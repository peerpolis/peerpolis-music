-- 031_provenance_and_source_stats.sql
-- UI Milestone 89: preserve original download source provenance and probed
-- audio quality on offline pins, separate availability from origin, and feed
-- redacted per-source quality/success analytics.
--
-- Additive only. No path, URL, magnet, tracker, token or signed link column is
-- introduced. origin_info_hash stores only a normalized 40/64-char torrent
-- info hash for internal reciprocal-seeding association and is never exposed
-- through JSON, QML, analytics or logs.

ALTER TABLE offline_pins ADD COLUMN origin_provider_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_provider_name TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_delivery TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_debrid_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_source_label TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_release_title TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_group_name TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN origin_info_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN codec TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN bitrate_kbps INTEGER NOT NULL DEFAULT 0;
ALTER TABLE offline_pins ADD COLUMN sample_rate_hz INTEGER NOT NULL DEFAULT 0;
ALTER TABLE offline_pins ADD COLUMN bit_depth INTEGER NOT NULL DEFAULT 0;
ALTER TABLE offline_pins ADD COLUMN channels INTEGER NOT NULL DEFAULT 0;
