-- 010_album_warmup.sql
-- UI Milestone 15: aggregate display-warmup interval/outcome only.
-- Deliberately stores no album keys, MBIDs, titles, artists, URLs, infohashes, magnets,
-- or provider identities. Live candidate warmth is always in memory.

CREATE TABLE IF NOT EXISTS album_warmup (
    album_key_hash  TEXT PRIMARY KEY,      -- SHA-256 hex of the canonical album key
    state           TEXT NOT NULL DEFAULT 'idle'
                    CHECK (state IN ('idle', 'warming', 'ready', 'partial', 'failed', 'canceled')),
    reason          TEXT NOT NULL DEFAULT '',
    last_attempt_at INTEGER NOT NULL DEFAULT 0,   -- unix seconds
    last_ready_at   INTEGER NOT NULL DEFAULT 0,
    expires_at      INTEGER NOT NULL DEFAULT 0,
    album_tracks    INTEGER NOT NULL DEFAULT 0,
    target_tracks   INTEGER NOT NULL DEFAULT 0,
    ready_tracks    INTEGER NOT NULL DEFAULT 0,
    resolved_tracks INTEGER NOT NULL DEFAULT 0,
    tier1           INTEGER NOT NULL DEFAULT 0,
    tier2           INTEGER NOT NULL DEFAULT 0,
    tier3           INTEGER NOT NULL DEFAULT 0,
    tier4           INTEGER NOT NULL DEFAULT 0,
    updated_at      INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_album_warmup_attempt
    ON album_warmup(last_attempt_at);
