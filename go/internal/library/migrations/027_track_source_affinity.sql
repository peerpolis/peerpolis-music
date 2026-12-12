CREATE TABLE IF NOT EXISTS track_source_affinity (
    track_key       TEXT PRIMARY KEY,
    affinity_json   TEXT NOT NULL,
    updated_at_unix INTEGER NOT NULL
);
