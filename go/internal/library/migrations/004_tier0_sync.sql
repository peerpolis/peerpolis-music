CREATE TABLE IF NOT EXISTS library_tombstones (
    entity_type     TEXT NOT NULL,
    entity_key      TEXT NOT NULL,
    deleted_at_unix INTEGER NOT NULL,
    device_id       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (entity_type, entity_key)
);

CREATE INDEX IF NOT EXISTS idx_library_tombstones_deleted_at
    ON library_tombstones(deleted_at_unix DESC);

CREATE TABLE IF NOT EXISTS tier0_sync_state (
    id                  INTEGER PRIMARY KEY CHECK (id = 1),
    device_id           TEXT NOT NULL DEFAULT '',
    self_group_id       TEXT NOT NULL DEFAULT '',
    self_group_name     TEXT NOT NULL DEFAULT '',
    mount_id            TEXT NOT NULL DEFAULT '',
    sync_dir            TEXT NOT NULL DEFAULT '',
    last_sync_at_unix   INTEGER NOT NULL DEFAULT 0,
    last_export_digest  TEXT NOT NULL DEFAULT '',
    last_imported_files INTEGER NOT NULL DEFAULT 0,
    last_merged_changes INTEGER NOT NULL DEFAULT 0,
    last_error          TEXT NOT NULL DEFAULT ''
);
