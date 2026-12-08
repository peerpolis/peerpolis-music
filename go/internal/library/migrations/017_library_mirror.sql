-- 017_library_mirror.sql
-- UI Milestone 27.2: client-local library mirror for remote-daemon mode.
--
-- Mirrors the daemon's canonical Artist/Album/Track layout on the client
-- machine without reintroducing a flat duplicate directory, keeping one copy
-- per content_id across overlapping pin scopes, bounded LRU eviction for
-- auto_cache/prefetch entries, and content-id reconciliation.
--
-- No stream URL, magnet, tracker, token, or signed link is stored here.

CREATE TABLE IF NOT EXISTS library_mirror_items (
    content_id       TEXT PRIMARY KEY,
    rel_path         TEXT NOT NULL,
    mirror_root      TEXT NOT NULL,
    local_path       TEXT NOT NULL,
    size_bytes       INTEGER NOT NULL DEFAULT 0,
    pin_kind         TEXT NOT NULL DEFAULT 'deliberate'
                     CHECK (pin_kind IN ('deliberate','auto_cache','prefetch')),
    state            TEXT NOT NULL DEFAULT 'present'
                     CHECK (state IN ('present','missing','corrupt','evicted')),
    daemon_pin_id    TEXT NOT NULL DEFAULT '',
    pieces_root      TEXT NOT NULL DEFAULT '',
    artist           TEXT NOT NULL DEFAULT '',
    album            TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL DEFAULT 0,
    last_accessed_at INTEGER NOT NULL DEFAULT 0,
    last_verified_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_library_mirror_items_lru
    ON library_mirror_items(state, pin_kind, last_accessed_at);

CREATE INDEX IF NOT EXISTS idx_library_mirror_items_rel
    ON library_mirror_items(mirror_root, rel_path);

CREATE INDEX IF NOT EXISTS idx_library_mirror_items_path
    ON library_mirror_items(local_path);

CREATE TABLE IF NOT EXISTS library_mirror_refs (
    scope_type TEXT NOT NULL,
    scope_id   TEXT NOT NULL,
    track_key  TEXT NOT NULL,
    content_id TEXT NOT NULL REFERENCES library_mirror_items(content_id) ON DELETE CASCADE,
    pin_id     TEXT NOT NULL DEFAULT '',
    pin_kind   TEXT NOT NULL DEFAULT 'deliberate'
               CHECK (pin_kind IN ('deliberate','auto_cache','prefetch')),
    created_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (scope_type, scope_id, track_key)
);

CREATE INDEX IF NOT EXISTS idx_library_mirror_refs_content
    ON library_mirror_refs(content_id);

CREATE INDEX IF NOT EXISTS idx_library_mirror_refs_pin
    ON library_mirror_refs(pin_id);
