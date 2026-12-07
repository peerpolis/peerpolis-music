-- 015_search_history.sql
-- UI Milestone 30: client-local, bounded, deduplicated recent search queries.
--
-- Privacy contract: this table holds ONLY the normalized dedupe key, the latest
-- display text and a monotonic recency counter. It deliberately stores no
-- wall-clock timestamp, no filter, no result identifier, no play-history link,
-- no device/user identifier and no use count. Nothing in this table is ever sent
-- to peerpolisd, to a peer or to a metadata provider.
--
-- The recency counter is assigned inside the store transaction
-- (COALESCE(MAX(recency_seq), 0) + 1) so ordering is deterministic without a clock,
-- and eviction is a plain "keep the newest N" delete done in the same transaction.
-- The cap lives in Go (library.SearchHistoryCap = 20).

CREATE TABLE IF NOT EXISTS search_history (
    query_key   TEXT PRIMARY KEY,
    query_text  TEXT NOT NULL,
    recency_seq INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_search_history_recency
    ON search_history(recency_seq DESC);
