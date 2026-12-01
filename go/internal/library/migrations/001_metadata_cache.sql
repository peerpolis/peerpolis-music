CREATE TABLE IF NOT EXISTS metadata_cache (
    cache_key       TEXT PRIMARY KEY,
    provider        TEXT NOT NULL,
    entity_type     TEXT NOT NULL,
    payload_json    TEXT NOT NULL,
    etag            TEXT NOT NULL DEFAULT '',
    last_modified   TEXT NOT NULL DEFAULT '',
    fetched_at_unix INTEGER NOT NULL,
    expires_at_unix INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_metadata_cache_provider_expires
    ON metadata_cache(provider, expires_at_unix);

CREATE INDEX IF NOT EXISTS idx_metadata_cache_expires
    ON metadata_cache(expires_at_unix);
