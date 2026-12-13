-- 029_hashtag_navigation.sql
-- UI Milestone 80: local hashtag navigation index.
--
-- Hashtags are derived, never user-typed. This schema stores the normalized tag
-- vocabulary, one reference row per navigable entity (artist/album/track), the
-- tag <-> entity links with their winning source, a small dirty queue refreshed by
-- the local library write paths, and the resumable rebuild state.
--
-- Additive only: no existing table is rebuilt and no existing row is rewritten.
-- Normalization is implemented in Go (see hashtag.go); nothing is seeded here.

CREATE TABLE IF NOT EXISTS hashtags (
    tag_key         TEXT PRIMARY KEY,
    label           TEXT NOT NULL,
    -- Display quality of the stored label: count of lowercase letters. The best
    -- rank ever observed wins, with the binary-smallest label as the tie-break, so
    -- a shouted "JAZZ_FUSION" never replaces the nicer "Jazz Fusion" spelling.
    label_rank      INTEGER NOT NULL DEFAULT 0 CHECK (label_rank >= 0),
    updated_at_unix INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS hashtag_entity_refs (
    entity_kind       TEXT NOT NULL CHECK (entity_kind IN ('artist', 'album', 'track')),
    entity_id         TEXT NOT NULL,
    title             TEXT NOT NULL DEFAULT '',
    subtitle          TEXT NOT NULL DEFAULT '',
    cover_path        TEXT NOT NULL DEFAULT '',
    accent_hex        TEXT NOT NULL DEFAULT '#1DB954',
    artist_mbid       TEXT NOT NULL DEFAULT '',
    album_mbid        TEXT NOT NULL DEFAULT '',
    album_title       TEXT NOT NULL DEFAULT '',
    recording_mbid    TEXT NOT NULL DEFAULT '',
    track_key         TEXT NOT NULL DEFAULT '',
    release_type      TEXT NOT NULL DEFAULT '',
    release_date      TEXT NOT NULL DEFAULT '',
    duration_ms       INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    source_hash       TEXT NOT NULL DEFAULT '',
    refreshed_at_unix INTEGER NOT NULL,
    PRIMARY KEY (entity_kind, entity_id)
);

CREATE TABLE IF NOT EXISTS hashtag_links (
    tag_key         TEXT NOT NULL REFERENCES hashtags(tag_key) ON DELETE CASCADE,
    entity_kind     TEXT NOT NULL CHECK (entity_kind IN ('artist', 'album', 'track')),
    entity_id       TEXT NOT NULL,
    source          TEXT NOT NULL CHECK (source IN
                        ('curated', 'local_meta', 'musicbrainz_genre', 'musicbrainz_tag')),
    source_rank     INTEGER NOT NULL DEFAULT 0 CHECK (source_rank >= 0),
    weight          INTEGER NOT NULL DEFAULT 0,
    updated_at_unix INTEGER NOT NULL,
    PRIMARY KEY (tag_key, entity_kind, entity_id),
    FOREIGN KEY (entity_kind, entity_id)
        REFERENCES hashtag_entity_refs(entity_kind, entity_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_hashtag_links_entity
    ON hashtag_links(entity_kind, entity_id);

-- The PRIMARY KEY (tag_key, entity_kind, entity_id) already serves the tag page
-- and the tag list prefix scan; only the reverse entity lookup needs its own index.

CREATE INDEX IF NOT EXISTS idx_hashtag_refs_title
    ON hashtag_entity_refs(entity_kind, title COLLATE NOCASE);

CREATE TABLE IF NOT EXISTS hashtag_dirty (
    entity_kind    TEXT NOT NULL CHECK (entity_kind IN ('artist', 'album', 'track')),
    entity_id      TEXT NOT NULL,
    queued_at_unix INTEGER NOT NULL,
    PRIMARY KEY (entity_kind, entity_id)
);

CREATE INDEX IF NOT EXISTS idx_hashtag_dirty_queued
    ON hashtag_dirty(queued_at_unix, entity_kind, entity_id);

CREATE TABLE IF NOT EXISTS hashtag_index_state (
    state_key       TEXT PRIMARY KEY,
    value           TEXT NOT NULL DEFAULT '',
    updated_at_unix INTEGER NOT NULL
);
