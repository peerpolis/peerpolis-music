-- UI Milestone 69: migration & interop provenance.
--
-- Stores external source identity, a content fingerprint and aggregate counters
-- only. It never stores track rows, titles, paths or export filenames.

CREATE TABLE IF NOT EXISTS playlist_imports (
    id                     TEXT PRIMARY KEY,
    source                 TEXT NOT NULL,
    external_id            TEXT NOT NULL,
    playlist_id            TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    source_name            TEXT NOT NULL DEFAULT '',
    fingerprint            TEXT NOT NULL DEFAULT '',
    imported_entries       INTEGER NOT NULL DEFAULT 0,
    added_entries          INTEGER NOT NULL DEFAULT 0,
    duplicate_entries      INTEGER NOT NULL DEFAULT 0,
    unmatched_entries      INTEGER NOT NULL DEFAULT 0,
    identity_only_entries  INTEGER NOT NULL DEFAULT 0,
    first_imported_at_unix INTEGER NOT NULL,
    last_imported_at_unix  INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_playlist_imports_identity
    ON playlist_imports(source, external_id);

CREATE INDEX IF NOT EXISTS idx_playlist_imports_playlist
    ON playlist_imports(playlist_id);
