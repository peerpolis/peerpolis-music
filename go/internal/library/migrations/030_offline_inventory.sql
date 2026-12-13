-- 030_offline_inventory.sql
-- UI Milestone 75: derived offline inventory.
--
-- The inventory is a projection over offline_pins plus the local library mirror,
-- so no inventory table is created here. Only the last verification timestamp
-- (needed to distinguish "stale" from "available") and the indexes the paginated
-- projection needs are added.
--
-- No path, stream URL, token, magnet or content hash is stored by this migration.

ALTER TABLE offline_pins ADD COLUMN library_verified_at INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_offline_pins_content_id
    ON offline_pins(content_id) WHERE content_id != '';

CREATE INDEX IF NOT EXISTS idx_offline_pins_daemon_pin
    ON offline_pins(daemon_pin_id) WHERE daemon_pin_id != '';

CREATE INDEX IF NOT EXISTS idx_offline_pins_verify
    ON offline_pins(status, library_verified_at);

CREATE INDEX IF NOT EXISTS idx_offline_pins_sort
    ON offline_pins(lower(artist), lower(title), track_key);

CREATE INDEX IF NOT EXISTS idx_library_mirror_items_sort
    ON library_mirror_items(lower(artist), lower(title), content_id);

CREATE INDEX IF NOT EXISTS idx_library_mirror_refs_track_kind
    ON library_mirror_refs(track_key, pin_kind);
