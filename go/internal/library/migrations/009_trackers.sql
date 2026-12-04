CREATE TABLE IF NOT EXISTS trackers (
    id                 TEXT PRIMARY KEY,
    url_hash           TEXT NOT NULL,
    url                TEXT NOT NULL DEFAULT '',
    display_url        TEXT NOT NULL,
    scheme             TEXT NOT NULL,
    host               TEXT NOT NULL,
    host_scope         TEXT NOT NULL DEFAULT 'public',
    origin             TEXT NOT NULL,
    is_private         INTEGER NOT NULL DEFAULT 0,
    discovered         INTEGER NOT NULL DEFAULT 0,
    enabled            INTEGER NOT NULL DEFAULT 0,
    bound_infohash     TEXT NOT NULL DEFAULT '',
    seen_count         INTEGER NOT NULL DEFAULT 1,
    first_seen_at_unix INTEGER NOT NULL,
    last_seen_at_unix  INTEGER NOT NULL,
    CHECK (origin IN ('manual', 'magnet', 'metainfo', 'inspect', 'import')),
    CHECK (host_scope IN ('public', 'loopback', 'private', 'link_local', 'unspecified')),
    CHECK (is_private IN (0, 1)),
    CHECK (discovered IN (0, 1)),
    CHECK (enabled IN (0, 1)),
    CHECK (is_private = 0 OR enabled = 0),
    CHECK (is_private = 0 OR bound_infohash <> ''),
    CHECK (is_private = 0 OR url = ''),
    CHECK (is_private = 1 OR url <> ''),
    CHECK (host_scope = 'public' OR enabled = 0)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_trackers_identity
    ON trackers(url_hash, bound_infohash);

CREATE INDEX IF NOT EXISTS idx_trackers_enabled_open
    ON trackers(enabled, is_private, last_seen_at_unix DESC, id ASC);

CREATE INDEX IF NOT EXISTS idx_trackers_scan
    ON trackers(discovered, is_private, enabled, first_seen_at_unix);

CREATE INDEX IF NOT EXISTS idx_trackers_bound_infohash
    ON trackers(bound_infohash) WHERE bound_infohash <> '';

CREATE TABLE IF NOT EXISTS tracker_scan_state (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    last_scan_at_unix  INTEGER NOT NULL DEFAULT 0
);

INSERT OR IGNORE INTO tracker_scan_state (id, last_scan_at_unix) VALUES (1, 0);
