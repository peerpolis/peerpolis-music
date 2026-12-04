-- 011_debrid_cloud_jobs.sql
-- UI Milestone 19: server-side Debrid cloud-cache jobs + lifetime Debrid telemetry.
-- Deliberately stores NO tokens, signed URLs, HTTP headers, magnets, trackers, or
-- provider response bodies. Provider torrent ids are opaque local references.

CREATE TABLE IF NOT EXISTS debrid_cloud_jobs (
    job_id                    TEXT PRIMARY KEY,
    provider_id               TEXT NOT NULL,
    album_mbid                TEXT NOT NULL DEFAULT '',
    album_title               TEXT NOT NULL DEFAULT '',
    artist_name               TEXT NOT NULL DEFAULT '',
    info_hash                 TEXT NOT NULL,
    info_hash_v2              TEXT NOT NULL DEFAULT '',
    remote_torrent_id         TEXT NOT NULL DEFAULT '',
    status                    TEXT NOT NULL DEFAULT 'queued'
                              CHECK (status IN ('queued','downloading','ready','error','canceled')),
    wait_reason               TEXT NOT NULL DEFAULT ''
                              CHECK (wait_reason IN ('', 'backoff', 'awaiting_metadata',
                                                     'stalled', 'provider_auth', 'account_expired',
                                                     'daemon_offline', 'daemon_unsupported')),
    handoff_state             TEXT NOT NULL DEFAULT 'none'
                              CHECK (handoff_state IN ('none','queued','running','done','error','canceled')),
    handoff_error_code        TEXT NOT NULL DEFAULT '',
    handoff_scope_key         TEXT NOT NULL DEFAULT '',
    progress_percent          INTEGER NOT NULL DEFAULT 0
                              CHECK (progress_percent BETWEEN 0 AND 100),
    seeders                   INTEGER NOT NULL DEFAULT 0,
    speed_bps                 INTEGER NOT NULL DEFAULT 0,
    file_count                INTEGER NOT NULL DEFAULT 0,
    selected_files_json       TEXT NOT NULL DEFAULT '[]',
    tracklist_json            TEXT NOT NULL DEFAULT '[]',
    auto_download_after_cache INTEGER NOT NULL DEFAULT 0,
    error_code                TEXT NOT NULL DEFAULT '',
    error_text                TEXT NOT NULL DEFAULT '',
    attempts                  INTEGER NOT NULL DEFAULT 0,
    poll_failures             INTEGER NOT NULL DEFAULT 0,
    next_poll_at              INTEGER NOT NULL DEFAULT 0,
    last_polled_at            INTEGER NOT NULL DEFAULT 0,
    last_progress_at          INTEGER NOT NULL DEFAULT 0,
    open_transfer_ids_json    TEXT NOT NULL DEFAULT '[]',
    created_at                INTEGER NOT NULL DEFAULT 0,
    updated_at                INTEGER NOT NULL DEFAULT 0,
    ready_at                  INTEGER NOT NULL DEFAULT 0,
    terminal_at               INTEGER NOT NULL DEFAULT 0,
    UNIQUE (provider_id, info_hash)
);

CREATE INDEX IF NOT EXISTS idx_debrid_cloud_jobs_due
    ON debrid_cloud_jobs(status, next_poll_at);
CREATE INDEX IF NOT EXISTS idx_debrid_cloud_jobs_provider_status
    ON debrid_cloud_jobs(provider_id, status, created_at);
CREATE INDEX IF NOT EXISTS idx_debrid_cloud_jobs_ready
    ON debrid_cloud_jobs(provider_id, info_hash, status);
CREATE INDEX IF NOT EXISTS idx_debrid_cloud_jobs_terminal
    ON debrid_cloud_jobs(status, terminal_at);
CREATE INDEX IF NOT EXISTS idx_debrid_cloud_jobs_hash
    ON debrid_cloud_jobs(info_hash, status, updated_at);

CREATE TABLE IF NOT EXISTS debrid_stats (
    scope_key                  TEXT PRIMARY KEY,
    provider_id                TEXT NOT NULL DEFAULT '',
    availability_checks        INTEGER NOT NULL DEFAULT 0,
    availability_hits          INTEGER NOT NULL DEFAULT 0,
    availability_misses        INTEGER NOT NULL DEFAULT 0,
    availability_cache_memory  INTEGER NOT NULL DEFAULT 0,
    availability_cache_sqlite  INTEGER NOT NULL DEFAULT 0,
    availability_errors        INTEGER NOT NULL DEFAULT 0,
    api_calls                  INTEGER NOT NULL DEFAULT 0,
    api_failures               INTEGER NOT NULL DEFAULT 0,
    latency_ms_sum             INTEGER NOT NULL DEFAULT 0,
    latency_samples            INTEGER NOT NULL DEFAULT 0,
    err_auth                   INTEGER NOT NULL DEFAULT 0,
    err_rate_limited           INTEGER NOT NULL DEFAULT 0,
    err_unavailable            INTEGER NOT NULL DEFAULT 0,
    err_no_cache               INTEGER NOT NULL DEFAULT 0,
    err_other                  INTEGER NOT NULL DEFAULT 0,
    cloud_submitted            INTEGER NOT NULL DEFAULT 0,
    cloud_ready                INTEGER NOT NULL DEFAULT 0,
    cloud_failed               INTEGER NOT NULL DEFAULT 0,
    cloud_canceled             INTEGER NOT NULL DEFAULT 0,
    cloud_deleted              INTEGER NOT NULL DEFAULT 0,
    streams_opened             INTEGER NOT NULL DEFAULT 0,
    handoff_failures           INTEGER NOT NULL DEFAULT 0,
    bytes_ingested             INTEGER NOT NULL DEFAULT 0,
    bytes_seeded_estimated     INTEGER NOT NULL DEFAULT 0,
    created_at                 INTEGER NOT NULL DEFAULT 0,
    updated_at                 INTEGER NOT NULL DEFAULT 0
);
