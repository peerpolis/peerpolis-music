CREATE TABLE IF NOT EXISTS recently_played_hidden (
    album_key       TEXT PRIMARY KEY,
    hidden_at_unix  INTEGER NOT NULL
);
