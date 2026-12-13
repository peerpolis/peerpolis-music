-- UI Milestone 79: account tagging and terminal ignore reasons for the offline
-- scrobble queue. account_tag is a non-reversible label (sha256(session)[:8]) so a
-- row can never be delivered to a different account after a switch, and
-- ignore_reason lets the UI explain a permanent provider rejection.
ALTER TABLE scrobble_queue ADD COLUMN account_tag TEXT NOT NULL DEFAULT '';
ALTER TABLE scrobble_queue ADD COLUMN ignore_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_scrobble_queue_due
    ON scrobble_queue (provider, status, next_retry_at, listened_at);
