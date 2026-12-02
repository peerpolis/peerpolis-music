CREATE TABLE IF NOT EXISTS eq_presets (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    is_builtin  INTEGER NOT NULL DEFAULT 0,
    band_31     REAL NOT NULL DEFAULT 0.0,
    band_62     REAL NOT NULL DEFAULT 0.0,
    band_125    REAL NOT NULL DEFAULT 0.0,
    band_250    REAL NOT NULL DEFAULT 0.0,
    band_500    REAL NOT NULL DEFAULT 0.0,
    band_1000   REAL NOT NULL DEFAULT 0.0,
    band_2000   REAL NOT NULL DEFAULT 0.0,
    band_4000   REAL NOT NULL DEFAULT 0.0,
    band_8000   REAL NOT NULL DEFAULT 0.0,
    band_16000  REAL NOT NULL DEFAULT 0.0,
    preamp_db   REAL NOT NULL DEFAULT 0.0,
    updated_at  INTEGER NOT NULL DEFAULT 0
);

INSERT OR IGNORE INTO eq_presets (
    id, name, is_builtin,
    band_31, band_62, band_125, band_250, band_500,
    band_1000, band_2000, band_4000, band_8000, band_16000,
    preamp_db, updated_at
) VALUES
    ('flat',       'Flat',       1,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0, 0),
    ('rock',       'Rock',       1,  4.5,  3.5,  2.0, -1.0, -2.0,  0.5,  2.5,  3.5,  4.0,  4.5, -2.0, 0),
    ('jazz',       'Jazz',       1,  3.0,  2.0,  1.0,  2.0, -1.5, -1.5,  0.0,  1.5,  2.5,  3.5, -1.5, 0),
    ('classical',  'Classical',  1,  3.5,  2.5,  1.5,  0.5, -1.0, -1.0,  0.0,  2.0,  3.0,  4.0, -1.5, 0),
    ('electronic', 'Electronic', 1,  5.0,  4.0,  1.5,  0.0, -2.0,  1.5,  1.0,  2.5,  4.0,  5.0, -2.5, 0),
    ('bass_boost', 'Bass Boost', 1,  6.0,  5.0,  3.5,  1.5,  0.0,  0.0,  0.0,  0.0,  0.0,  0.0, -3.0, 0),
    ('vocal',      'Vocal',      1, -2.0, -1.5, -0.5,  1.5,  3.5,  4.0,  3.0,  1.5,  0.0, -1.0, -1.5, 0);

CREATE TABLE IF NOT EXISTS eq_device_bindings (
    device_id   TEXT PRIMARY KEY,
    device_name TEXT NOT NULL DEFAULT '',
    preset_id   TEXT NOT NULL REFERENCES eq_presets(id) ON DELETE CASCADE,
    enabled     INTEGER,
    updated_at  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_eq_device_bindings_preset
    ON eq_device_bindings(preset_id);

CREATE TABLE IF NOT EXISTS replaygain_cache (
    track_key      TEXT PRIMARY KEY,
    track_gain_db  REAL,
    track_peak     REAL,
    album_gain_db  REAL,
    album_peak     REAL,
    source         TEXT NOT NULL DEFAULT 'tags' CHECK (source IN ('tags', 'ebur128')),
    updated_at     INTEGER NOT NULL DEFAULT 0
);
