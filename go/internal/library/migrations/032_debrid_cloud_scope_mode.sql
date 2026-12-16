-- 032_debrid_cloud_scope_mode.sql
-- UI Milestone 92.1: explicit scope mode on Debrid cloud jobs.
--   ''            legacy/pre-M58 rows (fail-closed behaviour preserved)
--   'explicit'    SelectedFiles holds the exact torrent files to cache
--   'all'         explicit full-discography cache (every audio file is intended)
--   'match_album' deferred album scoping resolved from the provider's file list
-- Deliberately stores only this fixed enum string: no tokens, URLs, magnets or paths.

ALTER TABLE debrid_cloud_jobs ADD COLUMN scope_mode TEXT NOT NULL DEFAULT '';
