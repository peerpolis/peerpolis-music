CREATE TABLE IF NOT EXISTS http_addons (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    manifest_url     TEXT NOT NULL UNIQUE,
    base_url         TEXT NOT NULL,
    version          TEXT NOT NULL DEFAULT '',
    description      TEXT NOT NULL DEFAULT '',
    id_prefixes_json TEXT NOT NULL DEFAULT '[]',
    manifest_json    TEXT NOT NULL DEFAULT '{}',
    enabled          INTEGER NOT NULL DEFAULT 1,
    priority_order   INTEGER NOT NULL DEFAULT 0,
    created_at_unix  INTEGER NOT NULL,
    updated_at_unix  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_http_addons_priority
    ON http_addons(priority_order ASC, id ASC);

CREATE TABLE IF NOT EXISTS torznab_indexers (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    base_url        TEXT NOT NULL,
    api_key         TEXT NOT NULL DEFAULT '',
    categories      TEXT NOT NULL DEFAULT '3000,3040',
    enabled         INTEGER NOT NULL DEFAULT 1,
    priority_order  INTEGER NOT NULL DEFAULT 0,
    created_at_unix INTEGER NOT NULL,
    updated_at_unix INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_torznab_indexers_priority
    ON torznab_indexers(priority_order ASC, id ASC);

CREATE TABLE IF NOT EXISTS subprocess_plugins (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    version           TEXT NOT NULL DEFAULT '',
    description       TEXT NOT NULL DEFAULT '',
    plugin_dir        TEXT NOT NULL,
    executable        TEXT NOT NULL,
    args_json         TEXT NOT NULL DEFAULT '[]',
    timeout_ms        INTEGER NOT NULL DEFAULT 10000,
    manifest_json     TEXT NOT NULL DEFAULT '{}',
    enabled           INTEGER NOT NULL DEFAULT 1,
    priority_order    INTEGER NOT NULL DEFAULT 0,
    available         INTEGER NOT NULL DEFAULT 1,
    last_scanned_unix INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_subprocess_plugins_priority
    ON subprocess_plugins(priority_order ASC, id ASC);
