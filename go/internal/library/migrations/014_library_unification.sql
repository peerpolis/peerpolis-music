-- 014_library_unification.sql
-- UI Milestone 27: pin content in the daemon's unified library instead of owning a
-- second client-side copy.
--
-- offline_pins remains the client's offline scope bookkeeping, but a pinned row may
-- now point at a canonical daemon library path. `pin_kind` distinguishes deliberate
-- downloads from album auto-cache and prefetch; `daemon_pin_id` is the daemon pin id
-- used for unpin. `library_migrations` is the resumable legacy flat-offline import
-- journal: it records the local file, the daemon import outcome, and the canonical
-- path so a re-run is idempotent and deletion only happens after verification.
--
-- No stream URL, magnet, tracker, token, or signed link is stored here.

ALTER TABLE offline_pins ADD COLUMN pin_kind TEXT NOT NULL DEFAULT 'deliberate';
ALTER TABLE offline_pins ADD COLUMN daemon_pin_id TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN content_id TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN rel_path TEXT NOT NULL DEFAULT '';
ALTER TABLE offline_pins ADD COLUMN library_state TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_offline_pins_kind
    ON offline_pins(pin_kind, status);

CREATE TABLE IF NOT EXISTS library_migrations (
    local_path     TEXT PRIMARY KEY,
    pin_id         TEXT NOT NULL DEFAULT '',
    track_key      TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending'
                   CHECK (status IN ('pending','imported','duplicate','verified','deleted','failed')),
    content_id     TEXT NOT NULL DEFAULT '',
    canonical_path TEXT NOT NULL DEFAULT '',
    size_bytes     INTEGER NOT NULL DEFAULT 0,
    error          TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_library_migrations_status
    ON library_migrations(status, updated_at);
